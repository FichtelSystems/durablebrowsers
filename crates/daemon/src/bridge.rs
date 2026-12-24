//! `durablebrowsers mcp`: MCP over stdio for a client that starts programs, carried to the daemon.
//!
//! It answers the handshake and the tool list itself, so a client is never without its tools, and carries
//! calls. A daemon that does not run is started, one that is replaced by an update is waited for: the
//! agent sees a slower call, not an error.

use std::collections::HashMap;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use hyper::{Method, StatusCode};
use parking_lot::Mutex;
use serde_json::{Value, json};
use tokio::io::{AsyncBufRead, AsyncBufReadExt, AsyncWrite, AsyncWriteExt};
use tokio::sync::mpsc;
use tokio::task::AbortHandle;

use crate::ask::Ask;
use crate::link::{Link, Lost, PROJECT, Trust};
use crate::mcp::{Asked, Call, Mcp, client_name};

/// How long a call waits for a daemon that starts or is replaced, under the minute many clients wait.
const PATIENCE: Duration = Duration::from_secs(50);

/// Held open while the bridge runs: a browser whose bridge is here is nobody else's.
pub(crate) const HERE: &str = "/bridge";

pub(crate) struct Bridge {
    /// The tools that change nothing.
    reads: Vec<String>,
    mcp: Mcp,
    link: Arc<Link>,
    patience: Duration,
    key: KeyFile,
    /// The key that is sent now. Held while another one is made.
    sends: tokio::sync::Mutex<String>,
    client: String,
}

/// Where a client's key is.
#[derive(Default)]
pub(crate) struct KeyFile {
    path: Option<PathBuf>,
    /// The key itself, for a client without a file.
    given: String,
}

impl KeyFile {
    /// The file that was given, or what the variables say.
    pub(crate) fn find(file: Option<PathBuf>) -> KeyFile {
        let named = std::env::var_os("DURABLEBROWSERS_KEY_FILE").filter(|p| !p.is_empty());
        KeyFile {
            path: file.or_else(|| named.map(PathBuf::from)),
            given: std::env::var("DURABLEBROWSERS_KEY").unwrap_or_default(),
        }
    }

    /// Without either, the client's own file in the data folder, so that its next run is known again.
    pub(crate) fn or_at(&mut self, data: &Path, client: &str) {
        if self.path.is_some() || !self.given.is_empty() {
            return;
        }
        let plain = |c: char| c.is_ascii_alphanumeric() || "-_.".contains(c);
        let name: String = client.chars().filter(|c| plain(*c)).take(60).collect();
        let name = name.trim_matches('.');
        let name = if name.is_empty() { "mcp" } else { name };
        self.path = Some(data.join("clients").join(format!("{name}.key")));
    }

    /// The key as it is now, "" for none.
    pub(crate) fn read(&self) -> String {
        let read = |path| std::fs::read_to_string(path).unwrap_or_default();
        let key = self.path.as_ref().map(read);
        let key = key.unwrap_or_else(|| self.given.clone());
        key.trim().to_string()
    }

    fn write(&self, key: &str) -> std::io::Result<()> {
        let Some(path) = &self.path else {
            return Ok(());
        };
        if let Some(folder) = path.parent() {
            std::fs::create_dir_all(folder)?;
        }
        let new = path.with_extension(format!("new-{}", std::process::id()));
        crate::proof::private_file(&new, format!("{key}\n").as_bytes())?;
        std::fs::rename(&new, path)
    }
}

/// Who the bridge speaks for, sent with every call.
pub(crate) struct Who<'a> {
    pub(crate) client: &'a str,
    /// The program's name, when the client's own is not to be used.
    pub(crate) agent: &'a str,
    pub(crate) project: &'a Path,
    pub(crate) remote: &'a str,
}

impl Bridge {
    pub(crate) fn new(tools: Vec<Value>, link: Link, key: KeyFile, who: &Who) -> Bridge {
        let sends = key.read();
        link.bearer(&sends);
        link.set_header("durable-client", who.client);
        link.set_header("durable-agent", who.agent);
        link.set_header(
            PROJECT,
            &encode(&who.project.to_string_lossy().replace('\\', "/")),
        );
        link.set_header("durable-project-remote", &encode(who.remote));
        // One a running client: two of them in one folder each have a browser of their own.
        link.set_header("durable-instance", &crate::proof::random_hex(8));
        let reads = tools
            .iter()
            .filter(|t| t["annotations"]["readOnlyHint"] == true);
        Bridge {
            reads: reads
                .filter_map(|t| t["name"].as_str().map(str::to_string))
                .collect(),
            mcp: Mcp::new(tools),
            link: Arc::new(link),
            patience: PATIENCE,
            key,
            sends: sends.into(),
            client: who.client.to_string(),
        }
    }

    pub(crate) fn link(&self) -> Arc<Link> {
        self.link.clone()
    }

    #[cfg(test)]
    fn patient_for(mut self, patience: Duration) -> Bridge {
        self.patience = patience;
        self
    }

    /// Serves until the input ends. Calls run side by side; answers go out as they come. A call that is
    /// cancelled is let go of, which ends it in the daemon.
    pub(crate) async fn run(
        self,
        input: impl AsyncBufRead + Unpin,
        mut output: impl AsyncWrite + Unpin + Send + 'static,
        named: bool,
    ) -> std::io::Result<()> {
        let bridge = Arc::new(self);
        let (out, mut answers) = mpsc::unbounded_channel::<Value>();
        let writing = tokio::spawn(async move {
            while let Some(answer) = answers.recv().await {
                let mut line = answer.to_string().into_bytes();
                line.push(b'\n');
                output.write_all(&line).await?;
                output.flush().await?;
            }
            std::io::Result::Ok(())
        });
        let here = tokio::spawn({
            let bridge = bridge.clone();
            async move { bridge.link.stay(HERE).await }
        });
        let running: Arc<Mutex<HashMap<String, AbortHandle>>> = Arc::default();
        let mut lines = input.split(b'\n');
        let mut agent_known = named;
        while let Some(line) = lines.next_segment().await? {
            if line.iter().all(u8::is_ascii_whitespace) {
                continue;
            }
            if !agent_known && let Some(name) = client_name(&line) {
                bridge.link.set_header("durable-agent", &name);
                agent_known = true;
            }
            match bridge.mcp.read(&line) {
                Asked::Answered(answer) => {
                    let _ = out.send(answer);
                }
                Asked::Nothing => {}
                Asked::Cancelled(id) => {
                    if let Some(call) = running.lock().remove(&id.to_string()) {
                        call.abort();
                    }
                }
                Asked::Call(call) => {
                    let (bridge, out, calls) = (bridge.clone(), out.clone(), running.clone());
                    let id = call.id().to_string();
                    // Held until its name is written down: it may be done at once.
                    let mut names = running.lock();
                    let task = tokio::spawn(async move {
                        let answer = bridge.carry(&call).await;
                        if calls.lock().remove(&call.id().to_string()).is_some() {
                            let _ = out.send(answer);
                        }
                    });
                    names.insert(id, task.abort_handle());
                }
            }
        }
        // The client has gone: what still runs is answered to nobody.
        for (_, call) in running.lock().drain() {
            call.abort();
        }
        here.abort();
        writing.abort();
        Ok(())
    }

    async fn carry(&self, call: &Call) -> Value {
        let key = self.sends.lock().await.clone();
        let mut sent = self.send(call).await;
        if matches!(&sent, Ok(answer) if answer.status == StatusCode::UNAUTHORIZED) {
            match self.new_key(&key).await {
                Ok(()) => sent = self.send(call).await,
                Err(why) => tracing::warn!("no new key: {why}"),
            }
        }
        for _ in 0..2 {
            if !matches!(sent, Err(Lost::After)) || !self.only_reads(call) {
                break;
            }
            sent = self.send(call).await;
        }
        match sent {
            Ok(answer) if answer.status == StatusCode::OK => match answer.json() {
                Some(answer) => answer,
                None => call.say("the daemon answered something that is no answer", true),
            },
            Ok(answer) if answer.status == StatusCode::UNAUTHORIZED => call.say(
                "the daemon does not know this client's key. Nothing was done. `durablebrowsers connect all` in a terminal makes a new one; then start this client again",
                true,
            ),
            Ok(answer) => call.say(&answer.error(), true),
            Err(Lost::After) => call.say(
                "the daemon was replaced while it worked on this, so it may or may not have been done: look at the page (browser_snapshot) before you do it again",
                true,
            ),
            Err(Lost::Before(why)) => call.say(
                &format!(
                    "no browser: {why}. Nothing was done. `durablebrowsers doctor --fix` in a terminal says what is wrong and repairs it"
                ),
                true,
            ),
        }
    }

    /// Whether the call may be done twice.
    fn only_reads(&self, call: &Call) -> bool {
        self.reads.contains(&call.name)
            || ["browser_tabs", "browser_profiles"].contains(&call.name.as_str())
                && lists(&call.arguments)
    }

    async fn send(&self, call: &Call) -> Result<crate::link::Answer, Lost> {
        self.link
            .send(Method::POST, "/mcp", Some(&call.request()), self.patience)
            .await
    }

    /// Gets a key that counts, in place of `old`: the one that is in the file by now, or a new one, which any
    /// program of this user may have made. A key that was revoked is refused in another way and stays so.
    async fn new_key(&self, old: &str) -> Result<(), String> {
        let mut sends = self.sends.lock().await;
        if *sends != old {
            // Another call was here first.
            return Ok(());
        }
        let mut key = self.key.read();
        if key.is_empty() || key == old {
            let Trust::Folder(data) = self.link.trust() else {
                return Err("it is another computer's daemon".into());
            };
            let name = match self.client.as_str() {
                "" => "an MCP client",
                client => client,
            };
            let made = Ask::running(data)
                .owner(Method::POST, "/owner/keys", Some(&json!({"name": name})))
                .await
                .map_err(|e| e.to_string())?;
            key = made["secret"].as_str().unwrap_or_default().to_string();
            if let Err(e) = self.key.write(&key) {
                tracing::warn!("the new key holds for this run only: {e}");
            }
        }
        self.link.bearer(&key);
        *sends = key;
        Ok(())
    }
}

/// Whether arguments certainly ask for a list. The daemon takes other spellings too, `Action`, or all of them
/// as one text: those may change something.
fn lists(arguments: &Value) -> bool {
    match arguments {
        Value::Null => true,
        Value::Object(all) => all.iter().all(|(name, value)| match name.as_str() {
            "action" => value == "list",
            name => ["session", "id"].contains(&name),
        }),
        _ => false,
    }
}

/// Text for a header: what is not plain ASCII as percent signs, which the daemon reads back.
pub(crate) fn encode(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for byte in text.bytes() {
        if byte.is_ascii_graphic() && byte != b'%' || byte == b' ' {
            out.push(char::from(byte));
        } else {
            out.push_str(&format!("%{byte:02X}"));
        }
    }
    out
}

/// The repository's remote of a folder, without a login; "" when there is none.
pub(crate) async fn remote_of(folder: &Path) -> String {
    let mut command = std::process::Command::new("git");
    if let Some((distribution, path)) = wsl_folder(folder) {
        // Windows' git refuses a repository inside WSL, whose owner it does not know.
        command = std::process::Command::new("wsl.exe");
        command.args(["-d", &distribution, "--cd", &path, "--exec", "git"]);
    } else {
        command.arg("-C").arg(folder);
    }
    command.args(["remote", "get-url", "origin"]);
    command.stdin(std::process::Stdio::null());
    crate::spawn::detach(&mut command);
    let mut command = tokio::process::Command::from(command);
    command.kill_on_drop(true);
    // A folder on a network share or a stopped distribution must not hold the first call.
    match tokio::time::timeout(Duration::from_secs(5), command.output()).await {
        Ok(Ok(out)) if out.status.success() => {
            page::bare(String::from_utf8_lossy(&out.stdout).trim())
        }
        _ => String::new(),
    }
}

/// A folder of a WSL distribution as Windows names it (`\\wsl.localhost\Ubuntu\home\me`): the distribution
/// and the path in it.
pub(crate) fn wsl_folder(folder: &Path) -> Option<(String, String)> {
    let path = folder.to_string_lossy().replace('\\', "/");
    let lower = path.to_lowercase();
    let start = ["//wsl.localhost/", "//wsl$/"]
        .iter()
        .find(|p| lower.starts_with(*p))?
        .len();
    let (distribution, rest) = path[start..]
        .split_once('/')
        .unwrap_or((&path[start..], ""));
    (!distribution.is_empty()).then(|| (distribution.to_string(), format!("/{rest}")))
}

#[cfg(test)]
mod tests;
