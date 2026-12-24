//! A client's way to the daemon of a data folder: connections that carry something only after the daemon
//! proved itself on them, and a daemon that is started when none runs and waited for while it is replaced.

use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use axum::body::Bytes;
use http_body_util::{BodyExt, Full, Limited};
use hyper::client::conn::http1::{self, SendRequest};
use hyper::header::{CONTENT_TYPE, HOST};
use hyper::{Method, Request, StatusCode};
use hyper_util::rt::TokioIo;
use parking_lot::Mutex;
use serde_json::Value;
use tokio::net::TcpStream;
use tokio::time::Instant;

use crate::proof::{self, Owner};

/// How long a connection has until the daemon proved itself on it.
const PROVE: Duration = Duration::from_secs(3);
/// How long an update may leave its mark in the data folder and still be believed.
const UPDATE: Duration = Duration::from_secs(180);
const ANSWER_MAX: usize = 64 << 20;

/// The folder a client works in, and the proof that it may open its files.
pub(crate) const PROJECT: &str = "durable-project";
pub(crate) const PROJECT_PROOF: &str = "durable-project-proof";

/// Whom a client believes to be its daemon.
#[derive(Clone)]
pub(crate) enum Trust {
    /// The daemon of this data folder.
    Folder(PathBuf),
    /// The daemon of this data folder, when it knows this key.
    FolderKey { data: PathBuf, key: String },
    /// One at an address of loopback that knows this key: a port forwarded from another computer, whose
    /// daemon cannot know the address it is asked at.
    Key { address: String, key: String },
}

/// Why nothing came back.
#[derive(Debug)]
pub(crate) enum Lost {
    /// Nothing was sent: it can be tried again.
    Before(String),
    /// It was sent, and whether it was done is not known.
    After,
}

type Start = dyn Fn(&Path) -> std::io::Result<()> + Send + Sync;

pub(crate) struct Link {
    trust: Trust,
    headers: Mutex<Vec<(&'static str, String)>>,
    idle: Mutex<Vec<SendRequest<Full<Bytes>>>>,
    /// How a daemon is started; tests give their own.
    start: Arc<Start>,
    /// Whether it starts none while an update replaces the programs.
    heeds_update: bool,
}

pub(crate) struct Answer {
    pub(crate) status: StatusCode,
    pub(crate) body: Bytes,
}

impl Link {
    pub(crate) fn new(trust: Trust) -> Link {
        Link::starting(trust, crate::spawn::through_helper)
    }

    pub(crate) fn starting(
        trust: Trust,
        start: impl Fn(&Path) -> std::io::Result<()> + Send + Sync + 'static,
    ) -> Link {
        Link {
            trust,
            headers: Mutex::default(),
            idle: Mutex::default(),
            start: Arc::new(start),
            heeds_update: true,
        }
    }

    /// Starts a daemon also during an update, whose own step this is.
    pub(crate) fn at_once(mut self) -> Link {
        self.heeds_update = false;
        self
    }

    pub(crate) fn trust(&self) -> &Trust {
        &self.trust
    }

    /// Whether the daemon there is the one that is trusted.
    pub(crate) async fn is_known(&self) -> bool {
        self.connected().await.is_ok()
    }

    /// A header every request has from now on.
    pub(crate) fn set_header(&self, name: &'static str, value: &str) {
        let value: String = value
            .chars()
            .map(|c| {
                if c.is_ascii() && !c.is_ascii_control() {
                    c
                } else {
                    '?'
                }
            })
            .collect();
        let mut headers = self.headers.lock();
        headers.retain(|(n, _)| *n != name);
        if !value.is_empty() {
            headers.push((name, value));
        }
    }

    pub(crate) fn bearer(&self, secret: &str) {
        self.set_header("authorization", &format!("Bearer {secret}"));
    }

    /// Shows the daemon that this client may open the files of the project it names. With each connection:
    /// before the first one the daemon may not have made its token.
    fn prove_project(&self, owner: &Owner) {
        let proof = {
            let headers = self.headers.lock();
            let project = headers.iter().find(|(name, _)| *name == PROJECT);
            project.map(|(_, project)| owner.prove_project(project))
        };
        if let Some(proof) = proof {
            self.set_header(PROJECT_PROOF, &proof);
        }
    }

    /// Sends one request, starting the daemon when none runs and waiting for it up to `patience`.
    pub(crate) async fn send(
        &self,
        method: Method,
        path: &str,
        body: Option<&Value>,
        patience: Duration,
    ) -> Result<Answer, Lost> {
        let end = Instant::now() + patience;
        let body = body.map(|b| Bytes::from(b.to_string())).unwrap_or_default();
        let mut started = false;
        loop {
            let (why, wait) = match self.connected().await {
                Ok(mut connection) => match self
                    .exchange(&mut connection, method.clone(), path, body.clone())
                    .await
                {
                    Ok(answer) if answer.status == StatusCode::SERVICE_UNAVAILABLE => {
                        // It is ending: the next one is about to start.
                        ("the daemon is ending".to_string(), 200)
                    }
                    Ok(answer) => {
                        if connection.ready().await.is_ok() {
                            self.idle.lock().push(connection);
                        }
                        return Ok(answer);
                    }
                    Err(Lost::Before(why)) => (why, 50),
                    Err(Lost::After) => return Err(Lost::After),
                },
                Err(why) => {
                    if let Trust::Folder(data) = &self.trust
                        && !started
                        && !(self.heeds_update && updating(data))
                        && !crate::lock::is_held(data)
                    {
                        started = true;
                        let (start, data) = (self.start.clone(), data.clone());
                        let done = tokio::task::spawn_blocking(move || start(&data)).await;
                        if let Err(e) = done.unwrap_or_else(|e| Err(std::io::Error::other(e))) {
                            return Err(Lost::Before(format!(
                                "the daemon could not be started: {e}"
                            )));
                        }
                    }
                    (why, 150)
                }
            };
            if Instant::now() + Duration::from_millis(wait) >= end {
                return Err(Lost::Before(why));
            }
            tokio::time::sleep(Duration::from_millis(wait)).await;
        }
    }

    /// Holds a request open for as long as the caller waits, so that the daemon knows it is here. It starts
    /// no daemon, and finds the next one after an update.
    pub(crate) async fn stay(&self, path: &str) {
        loop {
            if let Ok(mut connection) = self.connected().await {
                let _ = self
                    .exchange(&mut connection, Method::GET, path, Bytes::new())
                    .await;
            }
            tokio::time::sleep(Duration::from_secs(2)).await;
        }
    }

    async fn exchange(
        &self,
        connection: &mut SendRequest<Full<Bytes>>,
        method: Method,
        path: &str,
        body: Bytes,
    ) -> Result<Answer, Lost> {
        let mut request = Request::builder()
            .method(method)
            .uri(path)
            .header(HOST, self.address().map_err(Lost::Before)?)
            .header(CONTENT_TYPE, "application/json")
            .header("accept", "application/json, text/event-stream");
        for (name, value) in self.headers.lock().iter() {
            request = request.header(*name, value);
        }
        let request = request
            .body(Full::new(body))
            .map_err(|e| Lost::Before(e.to_string()))?;
        let response = connection.send_request(request).await.map_err(|e| {
            // Closed while it was idle: the daemon never saw the request.
            if e.is_canceled() || (e.is_closed() && !e.is_incomplete_message()) {
                Lost::Before("the connection was closed".into())
            } else {
                Lost::After
            }
        })?;
        let status = response.status();
        let body = Limited::new(response.into_body(), ANSWER_MAX)
            .collect()
            .await
            .map_err(|_| Lost::After)?
            .to_bytes();
        Ok(Answer { status, body })
    }

    /// A connection on which the daemon has proved itself.
    async fn connected(&self) -> Result<SendRequest<Full<Bytes>>, String> {
        loop {
            let idle = self.idle.lock().pop();
            match idle {
                Some(connection) if connection.is_closed() => {}
                Some(mut connection) => {
                    if connection.ready().await.is_ok() {
                        return Ok(connection);
                    }
                }
                None => break,
            }
        }
        match tokio::time::timeout(PROVE, self.prove()).await {
            Ok(connected) => connected,
            Err(_) => Err("the daemon does not answer".into()),
        }
    }

    fn address(&self) -> Result<String, String> {
        match &self.trust {
            Trust::Key { address, .. } => Ok(address.clone()),
            Trust::Folder(data) | Trust::FolderKey { data, .. } => {
                let address = std::fs::read_to_string(data.join("daemon.addr"))
                    .map_err(|_| "no daemon runs".to_string())?;
                match address.trim().parse::<std::net::SocketAddr>() {
                    Ok(at) if at.ip().is_loopback() && at.port() != 0 => Ok(at.to_string()),
                    _ => Err("daemon.addr holds no address of this computer".into()),
                }
            }
        }
    }

    async fn prove(&self) -> Result<SendRequest<Full<Bytes>>, String> {
        let address = self.address()?;
        let stream = TcpStream::connect(&address)
            .await
            .map_err(|_| "no daemon answers".to_string())?;
        let _ = stream.set_nodelay(true);
        let (mut connection, driver) = http1::handshake(TokioIo::new(stream))
            .await
            .map_err(|e| e.to_string())?;
        tokio::spawn(async move {
            let _ = driver.await;
        });
        let challenge = proof::random_hex(16);
        let of_key = |key: &str, at: Option<&str>| {
            let (id, proof) = proof::expected_of_key(key, &challenge, at)
                .ok_or("this is no durablebrowsers key")?;
            Ok::<_, String>((format!("&key={id}"), proof))
        };
        let (field, (query, expected)) = match &self.trust {
            Trust::Folder(data) => {
                let owner = Owner::read(data)
                    .ok()
                    .flatten()
                    .ok_or("the data folder has no owner token yet")?;
                self.prove_project(&owner);
                let proof = owner.prove_at(&challenge, &address);
                ("proofAt", (String::new(), proof))
            }
            Trust::FolderKey { key, .. } => ("keyProofsAt", of_key(key, Some(&address))?),
            Trust::Key { key, .. } => ("keyProofs", of_key(key, None)?),
        };
        let request = Request::builder()
            .uri(format!("/api/v1/health?challenge={challenge}{query}"))
            .header(HOST, &address)
            .body(Full::default())
            .map_err(|e| e.to_string())?;
        let stranger = || {
            format!("what answers on {address} is not the daemon asked for: nothing was sent to it")
        };
        let response = connection
            .send_request(request)
            .await
            .map_err(|_| stranger())?;
        if response.status() != StatusCode::OK {
            return Err(stranger());
        }
        let body = Limited::new(response.into_body(), 1 << 16)
            .collect()
            .await
            .map_err(|_| stranger())?
            .to_bytes();
        let health: Value = serde_json::from_slice(&body).map_err(|_| stranger())?;
        // One proof, or several of a key.
        let told = match &health[field] {
            Value::Array(several) => several.as_slice(),
            one => std::slice::from_ref(one),
        };
        let mut told = told.iter().filter_map(Value::as_str);
        if !told.any(|p| proof::same(p.as_bytes(), expected.as_bytes())) {
            return Err(stranger());
        }
        connection.ready().await.map_err(|e| e.to_string())?;
        Ok(connection)
    }
}

/// An update is replacing the programs: a daemon started now would hold the file it is about to write.
fn updating(data: &Path) -> bool {
    std::fs::metadata(data.join("updating"))
        .and_then(|m| m.modified())
        .is_ok_and(|at| at.elapsed().is_ok_and(|age| age < UPDATE))
}

impl std::fmt::Display for Lost {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Lost::Before(why) => f.write_str(why),
            Lost::After => f.write_str("the daemon ended while it worked on this"),
        }
    }
}

impl Answer {
    pub(crate) fn json(&self) -> Option<Value> {
        serde_json::from_slice(&self.body).ok()
    }

    /// The answer's own words for a refusal.
    pub(crate) fn error(&self) -> String {
        self.json()
            .and_then(|b| b["error"]["message"].as_str().map(str::to_string))
            .unwrap_or_else(|| format!("the daemon answered {}", self.status))
    }
}
