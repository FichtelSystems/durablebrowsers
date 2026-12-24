//! Who is who on this computer's loopback, where any program may listen on any port: the daemon proves that
//! it is the one of a data folder before anybody sends it a secret.
//!
//! A client sends a random challenge; the daemon answers with an HMAC of it under the owner's token, which
//! only programs of this user can read in the data folder. A client without the folder (over an SSH
//! forward) checks an HMAC under its own key's hash instead. Bridges of 1.6 ask the same way.
//!
//! A stranger on a port the daemon once had could fetch such a proof from where the daemon is now. So there
//! is a second one, over the address too, which a client that knows the address from the data folder asks for.

use std::io;
use std::path::Path;

use hmac::{Hmac, KeyInit, Mac};
use sha2::{Digest, Sha256};

const OWNER: &str = "durablebrowsers health proof v1\0";
const OWNER_AT: &str = "durablebrowsers health proof at v1\0";
const KEY: &str = "durablebrowsers key proof v1\0";
const KEY_AT: &str = "durablebrowsers key proof at v1\0";
const DECOY: &str = "durablebrowsers key proof decoy v1\0";
const PROJECT: &str = "durablebrowsers project proof v1\0";

/// The secret of a data folder: whoever can read the file is its owner.
#[derive(Clone)]
pub(crate) struct Owner(String);

impl Owner {
    /// Reads the token; `None` when the folder has none.
    pub(crate) fn read(data: &Path) -> io::Result<Option<Owner>> {
        match std::fs::read_to_string(data.join("owner.token")) {
            Ok(token) if token.trim().len() >= 32 => Ok(Some(Owner(token.trim().to_string()))),
            Ok(_) => Ok(None),
            Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(None),
            Err(e) => Err(e),
        }
    }

    /// Reads the token, or makes one: for the daemon alone, under its lock of the folder.
    pub(crate) fn read_or_make(data: &Path) -> io::Result<Owner> {
        if let Some(owner) = Owner::read(data)? {
            return Ok(owner);
        }
        let token = random_hex(32);
        // Written whole or not at all.
        let new = data.join("owner.token.new");
        private_file(&new, token.as_bytes())?;
        std::fs::rename(&new, data.join("owner.token"))?;
        Ok(Owner(token))
    }

    pub(crate) fn token(&self) -> &str {
        &self.0
    }

    pub(crate) fn is(&self, sent: &str) -> bool {
        same(sent.as_bytes(), self.0.as_bytes())
    }

    pub(crate) fn prove(&self, challenge: &str) -> String {
        sign(self.0.as_bytes(), &[OWNER, challenge])
    }

    /// The proof of the daemon that listens on `address`, as `127.0.0.1:4330`.
    pub(crate) fn prove_at(&self, challenge: &str, address: &str) -> String {
        sign(self.0.as_bytes(), &[OWNER_AT, challenge, "\0", address])
    }

    /// A client's proof that it runs as this user, who may open the files of the project it names. `project`
    /// is the header as it is sent.
    pub(crate) fn prove_project(&self, project: &str) -> String {
        sign(self.0.as_bytes(), &[PROJECT, project])
    }

    pub(crate) fn is_project_proof(&self, project: &str, sent: &str) -> bool {
        same(sent.as_bytes(), self.prove_project(project).as_bytes())
    }

    /// The two proofs that a daemon knows a key: the first under its hash, the second a decoy, as 1.6
    /// has them. An unknown key gets two decoys, so that nobody learns which ids there are. With `at` they
    /// are for the daemon at that address.
    pub(crate) fn prove_key(
        &self,
        hash: Option<&[u8]>,
        id: &str,
        challenge: &str,
        at: Option<&str>,
    ) -> [String; 2] {
        let decoy = |n: u8| {
            let mut mac = keyed(self.0.as_bytes());
            mac.update(DECOY.as_bytes());
            mac.update(&[n]);
            mac.finalize().into_bytes().to_vec()
        };
        let first = hash.map_or_else(|| decoy(0), <[u8]>::to_vec);
        [first, decoy(1)].map(|under| key_proof(&under, id, challenge, at))
    }
}

fn key_proof(hash: &[u8], id: &str, challenge: &str, at: Option<&str>) -> String {
    match at {
        None => sign(hash, &[KEY, id, "\0", challenge]),
        Some(address) => sign(hash, &[KEY_AT, id, "\0", challenge, "\0", address]),
    }
}

/// What a client that holds a key expects of a daemon that knows it: the key's id and the proof. `None`
/// when it is no key of ours.
pub(crate) fn expected_of_key(
    key: &str,
    challenge: &str,
    at: Option<&str>,
) -> Option<(String, String)> {
    let (id, secret) = key.strip_prefix("dbk_")?.split_once('_')?;
    if !valid_key_id(id) || secret.is_empty() {
        return None;
    }
    let hash = Sha256::digest(secret.as_bytes());
    Some((id.to_string(), key_proof(&hash, id, challenge, at)))
}

pub(crate) fn valid_challenge(challenge: &str) -> bool {
    (32..=128).contains(&challenge.len())
        && challenge
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'_' || b == b'-')
}

pub(crate) fn valid_key_id(id: &str) -> bool {
    (1..=64).contains(&id.len()) && id.bytes().all(|b| b.is_ascii_alphanumeric())
}

/// Compares without telling by its time how much is equal.
pub(crate) fn same(a: &[u8], b: &[u8]) -> bool {
    a.len() == b.len() && a.iter().zip(b).fold(0, |all, (a, b)| all | (a ^ b)) == 0
}

pub(crate) fn random_hex(bytes: usize) -> String {
    let mut random = vec![0; bytes];
    getrandom::fill(&mut random).expect("the system gives random bytes");
    hex(&random)
}

/// Writes a file that only this user reads. On Windows the data folder's own access list says so.
pub(crate) fn private_file(path: &Path, data: &[u8]) -> io::Result<()> {
    use std::io::Write;
    let mut options = std::fs::OpenOptions::new();
    options.write(true).create(true).truncate(true);
    #[cfg(unix)]
    std::os::unix::fs::OpenOptionsExt::mode(&mut options, 0o600);
    options.open(path)?.write_all(data)
}

fn keyed(key: &[u8]) -> Hmac<Sha256> {
    Hmac::new_from_slice(key).expect("HMAC takes a key of any length")
}

fn sign(key: &[u8], parts: &[&str]) -> String {
    let mut mac = keyed(key);
    for part in parts {
        mac.update(part.as_bytes());
    }
    hex(&mac.finalize().into_bytes())
}

fn hex(bytes: &[u8]) -> String {
    bytes.iter().map(|b| format!("{b:02x}")).collect()
}

#[cfg(test)]
mod tests {
    use super::*;

    const TOKEN: &str = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";
    const CHALLENGE: &str = "00112233445566778899aabbccddeeff";

    #[test]
    fn a_proof_is_the_one_a_bridge_of_1_6_expects() {
        // Made with openssl from the same token and challenge.
        let owner = Owner(TOKEN.into());
        assert_eq!(
            owner.prove(CHALLENGE),
            "cbaaf6047a443d9714d41b15e09dac1febe692a171641c333add39454efe46e4"
        );
        let (id, proof) = expected_of_key("dbk_3ub9b8x8_s3cret", CHALLENGE, None).unwrap();
        assert_eq!(id, "3ub9b8x8");
        assert_eq!(
            proof,
            "23a5bf203876c3b384175a7006a25cfafb2abcef1b6dce82daf1228002933675"
        );
        let hash = Sha256::digest(b"s3cret");
        let proofs = owner.prove_key(Some(&hash), &id, CHALLENGE, None);
        assert_eq!(proofs[0], proof);
        assert!(!owner.prove_key(None, &id, CHALLENGE, None).contains(&proof));
    }

    #[test]
    fn a_proof_for_an_address_is_for_that_one_alone() {
        const HERE: &str = "127.0.0.1:4330";
        const THERE: &str = "127.0.0.1:4331";
        let owner = Owner(TOKEN.into());
        let proof = owner.prove_at(CHALLENGE, HERE);
        // The window's program makes the same one.
        assert_eq!(
            proof,
            "5b00c3d449be1b48536737fb930a7719472adc679f26eb70b9aee20a9427983e"
        );
        assert_ne!(proof, owner.prove_at(CHALLENGE, THERE));
        assert_ne!(proof, owner.prove(CHALLENGE));

        let key = "dbk_3ub9b8x8_s3cret";
        let hash = Sha256::digest(b"s3cret");
        let expected = |at| expected_of_key(key, CHALLENGE, at).unwrap().1;
        let proofs = owner.prove_key(Some(&hash), "3ub9b8x8", CHALLENGE, Some(HERE));
        assert!(proofs.contains(&expected(Some(HERE))));
        assert!(!proofs.contains(&expected(Some(THERE))) && !proofs.contains(&expected(None)));
    }

    #[test]
    fn a_token_is_made_once_and_read_again() {
        let folder = tempfile::tempdir().unwrap();
        assert!(Owner::read(folder.path()).unwrap().is_none());
        let made = Owner::read_or_make(folder.path()).unwrap();
        assert_eq!(made.token().len(), 64);
        let read = Owner::read_or_make(folder.path()).unwrap();
        assert!(read.is(made.token()) && !read.is("") && !read.is(&made.token()[1..]));
    }

    #[test]
    fn what_is_no_key_proves_nothing() {
        for wrong in ["", "dbk_", "dbk_a", "dbk_a_", "dbl_a_b", "dbk_a-b_c"] {
            assert!(expected_of_key(wrong, CHALLENGE, None).is_none(), "{wrong}");
        }
        assert!(
            valid_challenge(CHALLENGE)
                && !valid_challenge("short")
                && !valid_challenge(&"é".repeat(20))
        );
    }
}
