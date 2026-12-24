//! AES-256-GCM under a random key in the data folder, which only this user may read.

use std::fs::File;
use std::io::{self, ErrorKind, Read, Write};
use std::os::unix::fs::MetadataExt;
use std::path::Path;

use aes_gcm::aead::{Aead, Payload};
use aes_gcm::{Aes256Gcm, KeyInit};
use zeroize::Zeroizing;

use crate::{Error, Result};

pub(super) const MARK: &str = "file";
const KEY: &str = "secrets.key";
const NONCE: usize = 12;

pub(super) fn seal(data: &Path, bound: &[u8], plain: &[u8]) -> Result<Vec<u8>> {
    let cipher = match key(data)? {
        Some(cipher) => cipher,
        None => {
            make(data).map_err(|e| Error::Key(format!("{KEY} could not be made: {e}")))?;
            key(data)?.ok_or_else(|| Error::Key(format!("{KEY} is gone again")))?
        }
    };
    let mut nonce = [0; NONCE];
    getrandom::fill(&mut nonce).map_err(|e| Error::Key(format!("no random bytes: {e}")))?;
    let payload = Payload {
        msg: plain,
        aad: bound,
    };
    let sealed = cipher
        .encrypt(&nonce.into(), payload)
        .map_err(|_| Error::Key("the secret could not be sealed".into()))?;
    Ok([&nonce[..], &sealed].concat())
}

pub(super) fn open(data: &Path, bound: &[u8], sealed: &[u8]) -> Result<Option<Zeroizing<Vec<u8>>>> {
    let (Some(cipher), Some((nonce, sealed))) = (key(data)?, sealed.split_first_chunk::<NONCE>())
    else {
        return Ok(None);
    };
    let payload = Payload {
        msg: sealed,
        aad: bound,
    };
    let plain = cipher.decrypt(&(*nonce).into(), payload);
    Ok(plain.ok().map(Zeroizing::new))
}

/// `None` when there is no key yet.
fn key(data: &Path) -> Result<Option<Aes256Gcm>> {
    let path = data.join(KEY);
    let unread = |e: io::Error| Error::Key(format!("{} cannot be read: {e}", path.display()));
    let mut file = match File::open(&path) {
        Ok(file) => file,
        Err(e) if e.kind() == ErrorKind::NotFound => return Ok(None),
        Err(e) => return Err(unread(e)),
    };
    let about = file.metadata().map_err(unread)?;
    if about.mode() & 0o077 != 0 {
        return Err(Error::Key(format!(
            "other users may read {0}, the key of the secrets, so it is not used: `chmod 600 '{0}'` makes it \
             private again",
            path.display()
        )));
    }
    if about.len() != 32 {
        return Err(Error::Key(format!(
            "{} is not a key of 32 bytes: move it away, and store the secrets anew",
            path.display()
        )));
    }
    let mut key = Zeroizing::new([0; 32]);
    file.read_exact(key.as_mut_slice()).map_err(unread)?;
    let cipher = Aes256Gcm::new_from_slice(key.as_slice());
    Ok(Some(cipher.expect("the key has 32 bytes")))
}

/// Whole or not at all, and never over one that is there: two may make it at the same time.
fn make(data: &Path) -> io::Result<()> {
    let mut key = Zeroizing::new([0; 32]);
    getrandom::fill(key.as_mut_slice()).map_err(io::Error::other)?;
    // Mode 0600 from the start.
    let mut file = tempfile::Builder::new().prefix(KEY).tempfile_in(data)?;
    file.write_all(key.as_slice())?;
    file.as_file().sync_all()?;
    match file.persist_noclobber(data.join(KEY)) {
        Ok(_) => File::open(data)?.sync_all(),
        Err(e) if e.error.kind() == ErrorKind::AlreadyExists => Ok(()),
        Err(e) => Err(e.error),
    }
}

#[cfg(test)]
mod tests {
    use std::fs::{self, Permissions};
    use std::os::unix::fs::PermissionsExt;

    use super::*;

    #[test]
    fn the_key_is_made_once_and_private() {
        let dir = tempfile::tempdir().unwrap();
        assert_eq!(open(dir.path(), b"a", &[7; 40]).unwrap(), None);
        assert!(!dir.path().join(KEY).exists());
        let sealed: Vec<_> = std::thread::scope(|scope| {
            let all: Vec<_> = (0..8)
                .map(|_| scope.spawn(|| seal(dir.path(), b"a", b"hunter2-value").unwrap()))
                .collect();
            all.into_iter().map(|t| t.join().unwrap()).collect()
        });
        for sealed in &sealed {
            let plain = open(dir.path(), b"a", sealed).unwrap().unwrap();
            assert_eq!(*plain, b"hunter2-value");
        }
        assert_ne!(sealed[0], sealed[1]);
        let names: Vec<_> = fs::read_dir(dir.path()).unwrap().collect();
        assert_eq!(names.len(), 1, "{names:?}");
        let mode = dir.path().join(KEY).metadata().unwrap().mode();
        assert_eq!(mode & 0o777, 0o600);
    }

    #[test]
    fn a_key_others_can_read_is_not_used() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join(KEY);
        let sealed = seal(dir.path(), b"a", b"hunter2-value").unwrap();
        for mode in [0o644, 0o640, 0o604, 0o620, 0o602] {
            fs::set_permissions(&path, Permissions::from_mode(mode)).unwrap();
            let opened = open(dir.path(), b"a", &sealed).unwrap_err().to_string();
            let refused = seal(dir.path(), b"a", b"other").unwrap_err().to_string();
            assert!(
                opened.contains("chmod 600") && opened == refused,
                "{opened}"
            );
        }
        fs::set_permissions(&path, Permissions::from_mode(0o600)).unwrap();
        assert!(open(dir.path(), b"a", &sealed).unwrap().is_some());
    }

    #[test]
    fn a_key_that_is_short_or_another_opens_nothing() {
        let dir = tempfile::tempdir().unwrap();
        let path = dir.path().join(KEY);
        let sealed = seal(dir.path(), b"a", b"hunter2-value").unwrap();
        let whole = fs::read(&path).unwrap();
        fs::write(&path, &whole[..31]).unwrap();
        assert!(matches!(
            open(dir.path(), b"a", &sealed),
            Err(Error::Key(_))
        ));
        assert!(matches!(seal(dir.path(), b"a", b"x"), Err(Error::Key(_))));
        fs::write(&path, [7; 32]).unwrap();
        assert_eq!(open(dir.path(), b"a", &sealed).unwrap(), None);
        fs::remove_file(&path).unwrap();
        assert_eq!(open(dir.path(), b"a", &sealed).unwrap(), None);
        assert!(!path.exists());
    }
}
