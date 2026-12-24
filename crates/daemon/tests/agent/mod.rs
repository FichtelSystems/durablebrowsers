//! An agent, as its client runs the built program: MCP on the bridge's standard input and output, the daemon
//! started by the first call, a real Chrome, the test site.

mod keyed;

use std::collections::HashMap;
use std::io::{BufRead, BufReader, Write};
use std::path::{Path, PathBuf};
use std::process::{Child, ChildStdin, ChildStdout, Command, Output, Stdio};
use std::sync::Arc;

use fixture::Site;
use serde_json::{Value, json};
use tokio::sync::{Semaphore, SemaphorePermit};

const PROGRAM: &str = env!("CARGO_BIN_EXE_durablebrowsers");

/// So many daemons with their browsers at once.
static ROOM: Semaphore = Semaphore::const_new(2);

/// A data folder of its own, a project folder and the test site. Its daemon ends with it.
pub(crate) struct World {
    pub(crate) site: Site,
    pub(crate) project: tempfile::TempDir,
    data: Arc<tempfile::TempDir>,
    _room: SemaphorePermit<'static>,
}

impl World {
    /// `None` when no real browser is wanted.
    pub(crate) async fn new() -> Option<World> {
        std::env::var_os("DURABLEBROWSERS_REAL_CHROME")?;
        let room = ROOM.acquire().await.expect("room");
        let data = tempfile::tempdir().expect("a data folder");
        // Never the port of a daemon that is in use on this computer.
        std::fs::write(data.path().join("config.toml"), "port = 0").expect("written");
        Some(World {
            site: Site::start().await,
            project: tempfile::tempdir().expect("a project"),
            data: Arc::new(data),
            _room: room,
        })
    }

    pub(crate) fn data(&self) -> &Path {
        self.data.path()
    }

    pub(crate) fn at(&self, path: &str) -> String {
        format!("{}{path}", self.site.url())
    }

    /// A run of a client that works in the project.
    pub(crate) fn agent(&self) -> Agent {
        Agent::start(self.data(), self.project.path(), "claude-code")
    }

    /// A client that speaks HTTP to the daemon, says that it works in the project, and has only a key.
    pub(crate) fn keyed(&self) -> keyed::Keyed {
        let key = self.said(&["key", "create", "far"]);
        keyed::Keyed::new(self.data(), self.project.path(), key.trim())
    }

    pub(crate) fn command(&self, args: &[&str]) -> Output {
        let mut command = Command::new(PROGRAM);
        command.arg("--data").arg(self.data()).args(args);
        command.output().expect("it runs")
    }

    /// What a command prints.
    pub(crate) fn said(&self, args: &[&str]) -> String {
        let done = self.command(args);
        let error = String::from_utf8_lossy(&done.stderr);
        assert!(done.status.success(), "{args:?}: {error}");
        String::from_utf8_lossy(&done.stdout).into_owned()
    }

    /// The daemon's process.
    pub(crate) fn daemon(&self) -> u32 {
        let now: Value = serde_json::from_str(&self.said(&["status", "--json"])).expect("JSON");
        now["pid"].as_u64().expect("a daemon runs") as u32
    }

    /// The first processes of the browsers that run.
    pub(crate) fn browsers(&self) -> Vec<u32> {
        let all = chrome::process::list(self.data()).expect("the processes");
        let first = all.iter().filter(|p| p.kind == "browser");
        first.map(|p| p.pid).collect()
    }
}

impl Drop for World {
    fn drop(&mut self) {
        let done = self.command(&["stop"]);
        if std::thread::panicking() {
            let log = std::fs::read_to_string(self.data().join("daemon.log"));
            println!("the daemon's log:\n{}", log.unwrap_or_default());
        } else {
            assert!(done.status.success(), "the daemon did not stop");
            assert!(self.browsers().is_empty(), "browsers are left");
        }
    }
}

/// One answer of a tool.
pub(crate) struct Said {
    pub(crate) text: String,
    pub(crate) pictures: usize,
    pub(crate) failed: bool,
}

impl Said {
    fn of(answer: &Value) -> Said {
        let content = answer["result"]["content"].as_array();
        let content = content.unwrap_or_else(|| panic!("no result: {answer}"));
        Said {
            text: content.iter().filter_map(|c| c["text"].as_str()).collect(),
            pictures: content.iter().filter(|c| c["type"] == "image").count(),
            failed: answer["result"]["isError"] == true,
        }
    }

    /// The browser that answered.
    pub(crate) fn session(&self) -> String {
        let first = self.text.split(' ').next().expect("a word");
        assert!(first.starts_with("s_"), "{}", self.text);
        first.to_string()
    }

    /// The ref on the first line that has all these words.
    pub(crate) fn r(&self, words: &str) -> String {
        let has =
            |line: &&str| line.contains("[ref=") && words.split(' ').all(|w| line.contains(w));
        let line = self.text.lines().find(has);
        let line = line.unwrap_or_else(|| panic!("no {words:?} in:\n{}", self.text));
        let from = line.find("[ref=").expect("it was looked for") + 5;
        line[from..].split(']').next().expect("a ref").to_string()
    }
}

pub(crate) struct Agent {
    bridge: Child,
    input: Option<ChildStdin>,
    output: BufReader<ChildStdout>,
    asked: u64,
    /// Answers that came while another one was waited for.
    early: HashMap<u64, Value>,
}

impl Agent {
    pub(crate) fn start(data: &Path, project: &Path, client: &str) -> Agent {
        let mut bridge = Command::new(PROGRAM)
            .arg("--data")
            .arg(data)
            .args(["mcp", "--client", client])
            .env_remove("DURABLEBROWSERS_KEY")
            .env_remove("DURABLEBROWSERS_KEY_FILE")
            .current_dir(project)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .spawn()
            .expect("the bridge starts");
        let mut agent = Agent {
            input: bridge.stdin.take(),
            output: BufReader::new(bridge.stdout.take().expect("its output")),
            bridge,
            asked: 0,
            early: HashMap::new(),
        };
        let hello = agent.ask(
            "initialize",
            json!({
                "protocolVersion": "2025-06-18",
                "capabilities": {},
                "clientInfo": {"name": "claude-code", "version": "1"},
            }),
        );
        assert_eq!(hello["result"]["serverInfo"]["name"], "durablebrowsers");
        agent.write(json!({"jsonrpc": "2.0", "method": "notifications/initialized"}));
        agent
    }

    fn write(&mut self, message: Value) {
        let input = self.input.as_mut().expect("its input");
        writeln!(input, "{message}").expect("the bridge reads");
        input.flush().expect("the bridge reads");
    }

    /// Sends a request and answers with its number.
    fn send(&mut self, method: &str, params: Value) -> u64 {
        self.asked += 1;
        let id = self.asked;
        self.write(json!({"jsonrpc": "2.0", "id": id, "method": method, "params": params}));
        id
    }

    fn answer(&mut self, id: u64) -> Value {
        if let Some(answer) = self.early.remove(&id) {
            return answer;
        }
        loop {
            let mut line = String::new();
            let read = self.output.read_line(&mut line).expect("the bridge writes");
            assert!(read > 0, "the bridge ended");
            let answer: Value = serde_json::from_str(&line).expect("a line of JSON");
            if answer["id"] == id {
                return answer;
            }
            if let Some(other) = answer["id"].as_u64() {
                self.early.insert(other, answer);
            }
        }
    }

    pub(crate) fn ask(&mut self, method: &str, params: Value) -> Value {
        let id = self.send(method, params);
        self.answer(id)
    }

    /// Calls a tool without waiting for its answer.
    pub(crate) fn begin(&mut self, tool: &str, args: Value) -> u64 {
        let name = format!("browser_{tool}");
        self.send("tools/call", json!({"name": name, "arguments": args}))
    }

    pub(crate) fn end_of(&mut self, id: u64) -> Said {
        Said::of(&self.answer(id))
    }

    pub(crate) fn call(&mut self, tool: &str, args: Value) -> Said {
        let id = self.begin(tool, args);
        self.end_of(id)
    }

    /// A call that has to work.
    pub(crate) fn does(&mut self, tool: &str, args: Value) -> Said {
        let said = self.call(tool, args.clone());
        assert!(!said.failed, "{tool} {args}: {}", said.text);
        said
    }

    /// A call that has to fail, with these words.
    pub(crate) fn fails(&mut self, tool: &str, args: Value, words: &str) -> Said {
        let said = self.call(tool, args.clone());
        assert!(
            said.failed && said.text.contains(words),
            "{tool} {args}: {}",
            said.text
        );
        said
    }

    /// The client ends.
    pub(crate) fn leave(mut self) {
        self.input.take();
        self.bridge.wait().expect("the bridge ends");
    }
}

impl Drop for Agent {
    fn drop(&mut self) {
        self.input.take();
        let _ = self.bridge.kill();
        let _ = self.bridge.wait();
    }
}

pub(crate) fn file(folder: &Path, name: &str, text: &str) -> PathBuf {
    let path = folder.join(name);
    std::fs::create_dir_all(path.parent().expect("a folder")).expect("made");
    std::fs::write(&path, text).expect("written");
    path
}
