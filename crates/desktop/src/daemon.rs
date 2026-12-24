//! The daemon of a data folder: found, checked, started, and asked. Any program may listen on a port of this
//! computer, so it proves that it knows the folder's secret before the secret is sent to it.

use std::net::SocketAddr;
use std::path::{Path, PathBuf};
use std::time::{Duration, SystemTime};

use hmac::{Hmac, KeyInit, Mac};
use hyper::Method;
use serde::de::DeserializeOwned;
use serde::{Deserialize, Serialize};
use sha2::Sha256;

use crate::child;
use crate::http::{Connection, Lost};

const PROOF: &str = "durablebrowsers health proof v1\0";
/// The one over the address too, which nobody can fetch from the daemon and pass on at another port.
const PROOF_AT: &str = "durablebrowsers health proof at v1\0";
const ENDED: &str = "The daemon has just ended";
/// How long `durablebrowsers start` may take.
const START: Duration = Duration::from_secs(60);

/// The file that tells everybody to wait for the next daemon instead of starting this one, and how long it
/// counts.
pub(crate) const UPDATING: &str = "updating";
const UPDATING_COUNTS: Duration = Duration::from_secs(180);

/// Where a daemon is and what opens it, as the page wants it.
#[derive(Clone, Debug, Serialize, PartialEq, Eq)]
pub(crate) struct Access {
    pub(crate) url: String,
    pub(crate) token: String,
}

/// Whether somebody works with a browser.
#[derive(Clone, Copy, Debug, Default, Deserialize, PartialEq, Eq)]
pub(crate) struct Status {
    #[serde(default)]
    pub(crate) sessions: u64,
    /// The end of the last call, in milliseconds since 1970.
    #[serde(default)]
    pub(crate) used: Option<u64>,
    pub(crate) busy: bool,
}

#[derive(Clone)]
pub(crate) struct Daemon {
    pub(crate) data: PathBuf,
    /// `durablebrowsers.exe`.
    pub(crate) program: PathBuf,
}

/// A daemon that proved itself.
pub(crate) struct Found {
    /// The one it proved itself on: the owner's token goes nowhere else.
    connection: Connection,
    version: String,
    owner: String,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Health {
    version: String,
    #[serde(default)]
    proof: String,
    #[serde(default)]
    proof_at: String,
}

#[derive(Deserialize)]
struct Token {
    token: String,
}

impl Daemon {
    pub(crate) fn new(data: PathBuf, program: PathBuf) -> Self {
        Self { data, program }
    }

    /// `None` when none runs. Somebody else on its port is an error.
    async fn find(&self) -> Result<Option<Found>, String> {
        match self.meet().await? {
            Some((found, true)) => Ok(Some(found)),
            Some((found, false)) => Err(stranger(found.connection.address())),
            None => Ok(None),
        }
    }

    /// The version of the one that runs, 1.x too, which does not say where it listens. Nothing is sent to it.
    pub(crate) async fn version(&self) -> Option<String> {
        let met = self.meet().await.ok().flatten();
        met.map(|(found, _)| found.version)
    }

    /// The daemon at the address in the data folder, and whether it proved that it listens there itself.
    async fn meet(&self) -> Result<Option<(Found, bool)>, String> {
        let Some(address) = read(&self.data.join("daemon.addr"))? else {
            return Ok(None);
        };
        let address: SocketAddr = address
            .parse()
            .map_err(|_| "daemon.addr in the data folder holds no address".to_owned())?;
        if !address.ip().is_loopback() {
            return Err(format!("{address} in daemon.addr is not this computer"));
        }
        let Some(owner) = read(&self.data.join("owner.token"))? else {
            return Ok(None);
        };
        let challenge = challenge();
        let path = format!("/api/v1/health?challenge={challenge}");
        let (connection, health) = match hello(address, &path).await {
            Ok(met) => met,
            Err(Lost::Nobody) => return Ok(None),
            Err(Lost::Broken(why)) => return Err(format!("The daemon does not answer: {why}")),
        };
        let at = format!("{challenge}\0{address}");
        let is_here = proves(&owner, PROOF_AT, &at, &health.proof_at);
        if !is_here && !proves(&owner, PROOF, &challenge, &health.proof) {
            return Err(stranger(address));
        }
        let found = Found {
            connection,
            version: health.version,
            owner,
        };
        Ok(Some((found, is_here)))
    }

    /// The daemon that runs, or the one that is started now.
    pub(crate) async fn ensure(&self) -> Result<Found, String> {
        while is_updating(&self.data) {
            if let Ok(Some(found)) = self.find().await {
                return Ok(found);
            }
            tokio::time::sleep(Duration::from_millis(500)).await;
        }
        if let Ok(Some(found)) = self.find().await {
            return Ok(found);
        }
        let this = self.clone();
        tokio::task::spawn_blocking(move || this.start(START))
            .await
            .map_err(|e| e.to_string())??;
        self.find()
            .await?
            .ok_or_else(|| "The daemon was started and does not answer".to_owned())
    }

    /// `durablebrowsers start`, which ends when the daemon answers.
    pub(crate) fn start(&self, limit: Duration) -> Result<(), String> {
        let data = self.data.as_os_str();
        child::run(
            &self.program,
            &["start".as_ref(), "--data".as_ref(), data],
            limit,
        )
        .map(drop)
    }

    /// Where the page finds the daemon, with a token that only reads.
    pub(crate) async fn access(&self) -> Result<Access, String> {
        let mut found = self.ensure().await?;
        let mut asked = found.ask(Method::POST, "/view/token").await?;
        if asked.is_none() {
            found = self.ensure().await?;
            asked = found.ask(Method::POST, "/view/token").await?;
        }
        let Token { token } = asked.ok_or(ENDED)?;
        let url = format!("http://{}", found.connection.address());
        Ok(Access { url, token })
    }

    /// `None` when none runs.
    pub(crate) async fn status(&self) -> Result<Option<Status>, String> {
        for _ in 0..2 {
            let Some(mut found) = self.find().await? else {
                return Ok(None);
            };
            if let Some(status) = found.ask(Method::GET, "/owner/status").await? {
                return Ok(Some(status));
            }
        }
        Err(ENDED.to_owned())
    }
}

impl Found {
    /// `None` when its connection was closed before anything was sent: who listens there now has to prove
    /// itself first.
    async fn ask<T: DeserializeOwned>(
        &mut self,
        method: Method,
        path: &str,
    ) -> Result<Option<T>, String> {
        match self.connection.ask(method, path, Some(&self.owner)).await {
            Ok(answer) => Ok(Some(answer)),
            Err(Lost::Nobody) => Ok(None),
            Err(Lost::Broken(why)) => Err(format!("The daemon does not answer {path}: {why}")),
        }
    }
}

async fn hello(address: SocketAddr, path: &str) -> Result<(Connection, Health), Lost> {
    let mut connection = Connection::open(address).await?;
    let health = connection.ask(Method::GET, path, None).await?;
    Ok((connection, health))
}

fn stranger(address: SocketAddr) -> String {
    format!("Another program answers at {address}, where durablebrowsers was")
}

/// Whether an installation is replacing the daemon right now.
pub(crate) fn is_updating(data: &Path) -> bool {
    let changed = std::fs::metadata(data.join(UPDATING)).and_then(|file| file.modified());
    changed.is_ok_and(|at| {
        SystemTime::now()
            .duration_since(at)
            .is_ok_and(|age| age < UPDATING_COUNTS)
    })
}

/// A small file's text; `None` when there is none.
fn read(path: &Path) -> Result<Option<String>, String> {
    match std::fs::read_to_string(path) {
        Ok(text) => Ok(Some(text.trim().to_owned()).filter(|text| !text.is_empty())),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(None),
        Err(e) => Err(format!("{} cannot be read: {e}", path.display())),
    }
}

fn challenge() -> String {
    let mut random = [0; 32];
    getrandom::fill(&mut random).expect("the system gives random bytes");
    random.iter().map(|b| format!("{b:02x}")).collect()
}

/// Whether the proof of this kind is one under the owner's token over these words.
fn proves(owner: &str, kind: &str, words: &str, proof: &str) -> bool {
    let bytes: Option<Vec<u8>> = (0..proof.len())
        .step_by(2)
        .map(|at| {
            let pair = proof.get(at..at + 2)?;
            u8::from_str_radix(pair, 16).ok()
        })
        .collect();
    let mut mac =
        Hmac::<Sha256>::new_from_slice(owner.as_bytes()).expect("HMAC takes a key of any length");
    mac.update(kind.as_bytes());
    mac.update(words.as_bytes());
    // Compared without telling by its time how much is right.
    bytes.is_some_and(|bytes| mac.verify_slice(&bytes).is_ok())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_proof_is_the_one_every_daemon_gives() {
        let owner = "0123456789abcdef".repeat(4);
        let challenge = "00112233445566778899aabbccddeeff";
        let proof = "cbaaf6047a443d9714d41b15e09dac1febe692a171641c333add39454efe46e4";
        assert!(proves(&owner, PROOF, challenge, proof));
        assert!(!proves(&owner[1..], PROOF, challenge, proof));
        assert!(!proves(&owner, PROOF, &challenge[1..], proof));
        for wrong in ["", "cb", "zz", "c", &proof[2..], "ééé"] {
            assert!(!proves(&owner, PROOF, challenge, wrong), "{wrong}");
        }
        let at = format!("{challenge}\0127.0.0.1:4330");
        let proof_at = "5b00c3d449be1b48536737fb930a7719472adc679f26eb70b9aee20a9427983e";
        assert!(proves(&owner, PROOF_AT, &at, proof_at));
        assert!(!proves(&owner, PROOF_AT, &at, proof));
        assert!(!proves(
            &owner,
            PROOF_AT,
            &at.replace("4330", "4331"),
            proof_at
        ));
    }

    /// The daemon's own answer to what `head` asks, for one that listens at `at`.
    fn proof_of(owner: &str, head: &str, at: Option<&str>) -> String {
        let challenge = head.split_once("challenge=").unwrap().1;
        let challenge = challenge.split_once(' ').unwrap().0;
        let mut mac = Hmac::<Sha256>::new_from_slice(owner.as_bytes()).unwrap();
        mac.update(at.map_or(PROOF, |_| PROOF_AT).as_bytes());
        mac.update(challenge.as_bytes());
        if let Some(at) = at {
            mac.update(format!("\0{at}").as_bytes());
        }
        let proof = mac.finalize().into_bytes();
        proof.iter().map(|b| format!("{b:02x}")).collect()
    }

    /// Answers one request on each connection as `answer` says, and gives everything it was sent.
    fn plays(
        folder: &Path,
        connections: usize,
        answer: impl Fn(usize, &str, &str) -> String + Send + 'static,
    ) -> std::thread::JoinHandle<String> {
        use std::io::{BufRead, BufReader, Write};
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let at = listener.local_addr().unwrap().to_string();
        std::fs::write(folder.join("daemon.addr"), &at).unwrap();
        std::thread::spawn(move || {
            let mut heard = String::new();
            for nth in 0..connections {
                let (mut stream, _) = listener.accept().unwrap();
                let lines = BufReader::new(stream.try_clone().unwrap()).lines();
                let head = lines
                    .map_while(Result::ok)
                    .take_while(|line| !line.is_empty());
                let head = head.collect::<Vec<_>>().join(" ");
                let body = answer(nth, &head, &at);
                let length = body.len();
                write!(
                    stream,
                    "HTTP/1.1 200 OK\r\nConnection: close\r\nContent-Length: {length}\r\n\r\n{body}"
                )
                .unwrap();
                heard.push_str(&head);
            }
            heard
        })
    }

    #[tokio::test]
    async fn who_takes_the_port_after_the_proof_never_sees_the_secret() {
        let folder = tempfile::tempdir().unwrap();
        let secret = "0123456789abcdef".repeat(4);
        std::fs::write(folder.path().join("owner.token"), &secret).unwrap();
        let owner = secret.clone();
        // The daemon proves itself and ends; the next to answer there is another program.
        let played = plays(folder.path(), 2, move |nth, head, at| match nth {
            0 => {
                let proof = proof_of(&owner, head, Some(at));
                format!(r#"{{"version":"2.0.0","proofAt":"{proof}"}}"#)
            }
            _ => r#"{"version":"2.0.0","busy":false}"#.to_owned(),
        });
        let daemon = Daemon::new(folder.path().to_owned(), stand_in());
        let why = daemon.status().await.unwrap_err();
        assert!(why.starts_with("Another program answers"), "{why}");
        let heard = played.join().unwrap();
        assert!(!heard.contains(&secret), "{heard}");
    }

    #[tokio::test]
    async fn a_proof_for_no_address_opens_nothing_but_the_version() {
        let folder = tempfile::tempdir().unwrap();
        let secret = "0123456789abcdef".repeat(4);
        std::fs::write(folder.path().join("owner.token"), &secret).unwrap();
        let owner = secret.clone();
        // As 1.x answers, and as one that passes the question on to the daemon at another port.
        let played = plays(folder.path(), 2, move |_, head, _| {
            let proof = proof_of(&owner, head, None);
            let elsewhere = proof_of(&owner, head, Some("127.0.0.1:1"));
            format!(r#"{{"version":"1.6.1","proof":"{proof}","proofAt":"{elsewhere}"}}"#)
        });
        let daemon = Daemon::new(folder.path().to_owned(), stand_in());
        let why = daemon.status().await.unwrap_err();
        assert!(why.starts_with("Another program answers"), "{why}");
        assert_eq!(daemon.version().await.as_deref(), Some("1.6.1"));
        assert!(!played.join().unwrap().contains(&secret));
    }

    /// `examples/stand-in.rs`, which `cargo test` builds.
    fn stand_in() -> PathBuf {
        let name = format!("examples/stand-in{}", std::env::consts::EXE_SUFFIX);
        let this = std::env::current_exe().unwrap();
        let mut built = this.ancestors().map(|folder| folder.join(&name));
        built.find(|file| file.exists()).expect("the stand-in")
    }

    #[tokio::test]
    async fn a_daemon_is_started_when_none_runs_and_answers_what_is_asked() {
        let folder = tempfile::tempdir().unwrap();
        let data = folder.path().join("data");
        let daemon = Daemon::new(data.clone(), stand_in());
        assert_eq!(daemon.status().await, Ok(None));
        let access = daemon.access().await.unwrap();
        assert!(access.url.starts_with("http://127.0.0.1:"), "{access:?}");
        assert_eq!(access.token, "dbv_stand-in");
        assert_eq!(daemon.access().await.unwrap(), access);
        let told = r#"{"version":"2.0.0","sessions":3,"used":1700000000000,"busy":true}"#;
        std::fs::write(data.join("status.json"), told).unwrap();
        let status = daemon.status().await.unwrap().unwrap();
        assert!(status.busy && status.sessions == 3 && status.used == Some(1_700_000_000_000));

        let args = ["stop".as_ref(), "--data".as_ref(), data.as_os_str()];
        child::run(&daemon.program, &args, START).unwrap();
        // Its address is still there and nobody listens at it.
        assert_eq!(daemon.status().await, Ok(None));
    }

    #[tokio::test]
    async fn a_program_that_took_the_port_never_sees_the_secret() {
        let folder = tempfile::tempdir().unwrap();
        let secret = "0123456789abcdef".repeat(4);
        std::fs::write(folder.path().join("owner.token"), &secret).unwrap();
        let stranger = plays(folder.path(), 1, |_, _, _| {
            let proof = "00".repeat(32);
            format!(r#"{{"ok":true,"version":"2.0.0","proof":"{proof}","proofAt":"{proof}"}}"#)
        });
        let daemon = Daemon::new(folder.path().to_owned(), stand_in());
        let why = daemon.status().await.unwrap_err();
        assert!(why.starts_with("Another program answers"), "{why}");
        assert!(!stranger.join().unwrap().contains(&secret));
    }

    #[test]
    fn an_update_counts_for_three_minutes() {
        let folder = tempfile::tempdir().unwrap();
        assert!(!is_updating(folder.path()));
        let file = std::fs::File::create(folder.path().join(UPDATING)).unwrap();
        assert!(is_updating(folder.path()));
        let before = SystemTime::now() - UPDATING_COUNTS - Duration::from_secs(1);
        file.set_modified(before).unwrap();
        assert!(!is_updating(folder.path()));
    }
}
