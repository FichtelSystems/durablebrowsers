//! A Windows machine that is none: files, a Claude Code that keeps its servers in its config, WSL
//! distributions, the daemon's keys, and a bridge that answers when its key file holds a key that works.
#![allow(unreachable_pub)]

use std::collections::{BTreeMap, HashMap};
use std::io;
use std::sync::{Arc, Mutex, MutexGuard};
use std::time::Duration;

use connect::{Cmd, KeyState, Keys, Secret, System, Talk};
use futures::future::BoxFuture;
use serde_json::{Value, json};
use tokio::io::{AsyncBufReadExt, AsyncWriteExt, BufReader, duplex, split};

pub const HOME: &str = r"C:\Users\me";
pub const PROGRAM: &str = r"C:\Program Files\durablebrowsers\durablebrowsers.exe";
pub const MOUNTED: &str = "/mnt/c/Program Files/durablebrowsers/durablebrowsers.exe";
pub const DATA: &str = r"C:\Users\me\.durablebrowsers";
pub const CONFIG: &str = r"C:\Users\me\.claude.json";
pub const SKILL: &str = r"C:\Users\me\.claude\skills\durablebrowsers\SKILL.md";
pub const KEY: &str = r"C:\Users\me\.durablebrowsers\clients\claude-code.key";
pub const UBUNTU_KEY: &str = r"C:\Users\me\.durablebrowsers\clients\claude-code-wsl-ubuntu.key";
/// In every secret of this machine.
pub const SECRET: &str = "s3cret";

#[derive(Default)]
pub struct Distro {
    pub name: String,
    pub runs: bool,
    pub claude: Option<String>,
    pub no_interop: bool,
    pub hangs: bool,
    pub config: Option<String>,
    pub unreadable: bool,
    pub skill: Option<String>,
}

#[derive(Default)]
pub struct State {
    pub files: BTreeMap<String, Vec<u8>>,
    pub private: Vec<String>,
    pub claude: String,
    pub distros: Vec<Distro>,
    pub add_fails: bool,
    /// What the bridge says instead of answering.
    pub bridge_fails: Option<String>,
    pub bridge_hangs: bool,
    /// Key id, whether it works; one that does not was revoked.
    pub keys: BTreeMap<String, bool>,
    pub keys_fail: bool,
    /// Every command line run.
    pub ran: Vec<String>,
}

#[derive(Clone, Default)]
pub struct Machine(Arc<Mutex<State>>);

impl Machine {
    pub fn new() -> Machine {
        let machine = Machine::default();
        {
            let mut state = machine.state();
            state.claude = format!(r"{HOME}\.local\bin\claude.exe");
            let claude = state.claude.clone();
            state.files.insert(claude, b"binary".to_vec());
            state.files.insert(PROGRAM.to_owned(), b"binary".to_vec());
            let distro = |name: &str| Distro {
                name: name.to_owned(),
                runs: true,
                claude: Some("/home/me/.nvm/versions/node/v24/bin/claude".to_owned()),
                ..Distro::default()
            };
            state.distros = vec![distro("Ubuntu"), distro("Debian"), distro("docker-desktop")];
        }
        machine
    }

    pub fn state(&self) -> MutexGuard<'_, State> {
        self.0.lock().unwrap()
    }

    /// The line durablebrowsers in the config on Windows.
    pub fn line(&self) -> Value {
        let state = self.state();
        let config = state.files.get(CONFIG).cloned().unwrap_or_default();
        servers(&String::from_utf8(config).unwrap())["durablebrowsers"].clone()
    }

    pub fn ubuntu_line(&self) -> Value {
        let config = self.state().distros[0].config.clone();
        servers(&config.unwrap_or_default())["durablebrowsers"].clone()
    }

    pub fn put(&self, path: &str, text: &str) {
        self.state()
            .files
            .insert(path.to_owned(), text.as_bytes().to_vec());
    }

    pub fn file(&self, path: &str) -> Option<String> {
        let file = self.state().files.get(path).cloned()?;
        Some(String::from_utf8(file).unwrap())
    }

    /// Everything that a setup can change.
    pub fn picture(&self) -> String {
        let state = self.state();
        let distros: Vec<_> = state
            .distros
            .iter()
            .map(|distro| (&distro.config, &distro.skill))
            .collect();
        format!("{:?} {distros:?} {:?}", state.files, state.keys)
    }

    pub fn working_keys(&self) -> usize {
        self.state().keys.values().filter(|works| **works).count()
    }
}

pub fn config(line: Value) -> String {
    json!({"numStartups": 3, "mcpServers": {"other": {"command": "x"}, "durablebrowsers": line}})
        .to_string()
}

fn servers(config: &str) -> Value {
    let config: Value = serde_json::from_str(config).unwrap_or_default();
    match &config["mcpServers"] {
        Value::Null => json!({}),
        servers => servers.clone(),
    }
}

/// `claude mcp ...` on the text of a config.
fn claude(config: &mut Option<String>, args: &[&str], fails: bool) -> Result<Vec<u8>, String> {
    let old = config.clone().unwrap_or_default();
    let mut all = servers(&old);
    match args {
        ["mcp", "remove", "--scope", "user", name] => {
            if all.as_object_mut().unwrap().remove(*name).is_none() {
                return Err(format!(
                    "claude failed: No MCP server found with name: {name}"
                ));
            }
        }
        ["mcp", "add", "--scope", "user", name, rest @ ..] => {
            if fails {
                return Err("claude failed: as asked".to_owned());
            }
            if all.get(*name).is_some() {
                return Err(format!("claude failed: MCP server {name} already exists"));
            }
            let end = rest.iter().position(|arg| *arg == "--").unwrap();
            let mut env = serde_json::Map::new();
            for pair in rest[..end].chunks(2) {
                assert_eq!(pair[0], "--env");
                let (name, value) = pair[1].split_once('=').unwrap();
                env.insert(name.to_owned(), value.into());
            }
            all[*name] = json!({
                "type": "stdio", "command": rest[end + 1], "args": rest[end + 2..], "env": env,
            });
        }
        _ => return Err(format!("claude failed: the fake does not know {args:?}")),
    }
    let mut new: Value = serde_json::from_str(&old).unwrap_or(json!({}));
    new["mcpServers"] = all;
    *config = Some(new.to_string());
    Ok(b"done\n".to_vec())
}

fn script(distro: &mut Distro, args: &[&str], input: &[u8], fails: bool) -> Result<String, String> {
    let ours = |skill: &str| skill.contains("durablebrowsers-skill: ours");
    let skill = match &distro.skill {
        None => "none",
        Some(skill) if ours(skill) => "ours",
        Some(_) => "other",
    };
    let ["-c", body, zero, rest @ ..] = args else {
        return Err(format!("sh failed: the fake does not know {args:?}"));
    };
    Ok(match (body.lines().next().unwrap(), skill) {
        ("# look", _) => {
            let program = rest[0].replace(r"C:\", "/mnt/c/").replace('\\', "/");
            let config = match &distro.config {
                _ if distro.unreadable => "@@config=unreadable\n".to_owned(),
                None => "@@config=none\n".to_owned(),
                Some(config) => format!("@@config\n{config}"),
            };
            format!(
                "hello from a login shell\n@@claude={}\n@@program={program}\n@@interop={}\n@@skill={skill}\n{config}",
                distro.claude.as_deref().unwrap_or_default(),
                u8::from(!distro.no_interop),
            )
        }
        ("# run", _) => {
            assert_eq!(Some(*zero), distro.claude.as_deref());
            claude(&mut distro.config, rest, fails)?;
            String::new()
        }
        ("# skill write", "other") => "other\n".to_owned(),
        ("# skill write", _) => {
            let new = String::from_utf8(input.to_vec()).unwrap();
            let same = distro.skill.as_ref() == Some(&new);
            distro.skill = Some(new);
            if same { "same\n" } else { "written\n" }.to_owned()
        }
        ("# skill remove", "ours") => {
            distro.skill = None;
            "removed\n".to_owned()
        }
        ("# skill remove", _) => format!("{skill}\n"),
        _ => return Err("sh failed: a script the fake does not know".to_owned()),
    })
}

impl State {
    fn wsl(&mut self, args: &[&str], input: &[u8]) -> Result<Vec<u8>, String> {
        let names = |on: &dyn Fn(&Distro) -> bool| {
            let all = self.distros.iter().filter(|distro| on(distro));
            let text: String = all.map(|distro| format!("{}\r\n", distro.name)).collect();
            text.encode_utf16().flat_map(u16::to_le_bytes).collect()
        };
        match args {
            ["-l", "-q"] => Ok(names(&|_| true)),
            ["-l", "--running", "-q"] => Ok(names(&|distro| distro.runs)),
            ["-d", name, "--cd", "~", "--exec", "sh", rest @ ..] => {
                let fails = self.add_fails;
                let distro = self.distros.iter_mut().find(|distro| distro.name == *name);
                let distro = distro.ok_or("wsl.exe failed: no distribution of that name")?;
                distro.runs = true;
                script(distro, rest, input, fails).map(String::into_bytes)
            }
            _ => Err(format!("wsl.exe failed: the fake does not know {args:?}")),
        }
    }

    fn note(&mut self, cmd: &Cmd) {
        let said = format!("{cmd:?}");
        assert!(!said.contains(SECRET), "{said}");
        self.ran
            .push(format!("{} {}", cmd.program, cmd.args.join(" ")));
    }

    /// Why the bridge does not start; none when it does.
    fn bridge_problem(&self, cmd: &Cmd) -> Option<String> {
        let env: HashMap<_, _> = cmd.env.iter().cloned().collect();
        let mut file = env.get("DURABLEBROWSERS_KEY_FILE").cloned();
        let args = cmd.args.join(" ");
        let program = if cmd.program == "wsl.exe" {
            let handed = "DURABLEBROWSERS_KEY_FILE";
            if !env["WSLENV"].split(':').any(|name| name == handed)
                || !args.contains(&format!("env WSLENV={handed} "))
            {
                file = None;
            }
            args.contains(&format!(" {MOUNTED} mcp "))
        } else {
            cmd.program == PROGRAM && args.starts_with("mcp ")
        };
        if !program {
            return Some("no such program".to_owned());
        }
        let held = file.and_then(|file| self.files.get(&file));
        let key = held.map(|key| Secret::new(String::from_utf8_lossy(key).trim()));
        let id = key.and_then(|key| key.id());
        if id.is_some_and(|id| self.keys.get(&id) == Some(&true)) {
            self.bridge_fails.clone()
        } else {
            Some("the key does not work".to_owned())
        }
    }
}

impl System for Machine {
    fn windows(&self) -> bool {
        true
    }

    fn run(&self, cmd: Cmd, limit: Duration) -> BoxFuture<'_, Result<Vec<u8>, String>> {
        Box::pin(async move {
            let args: Vec<&str> = cmd.args.iter().map(String::as_str).collect();
            let hangs = {
                let mut state = self.state();
                state.note(&cmd);
                let asked = args.get(1).copied().unwrap_or_default();
                let mut all = state.distros.iter();
                all.any(|distro| distro.hangs && distro.name == asked)
            };
            if hangs {
                tokio::time::sleep(limit).await;
                return Err("wsl.exe did not end in time".to_owned());
            }
            let mut state = self.state();
            if cmd.program == "wsl.exe" {
                return state.wsl(&args, &cmd.input);
            }
            assert_eq!(cmd.program, state.claude);
            let mut config = state
                .files
                .get(CONFIG)
                .map(|config| String::from_utf8(config.clone()).unwrap());
            let fails = state.add_fails;
            let result = claude(&mut config, &args, fails);
            if let Some(config) = config {
                state.files.insert(CONFIG.to_owned(), config.into_bytes());
            }
            result
        })
    }

    fn talk(&self, cmd: Cmd) -> Result<Talk, String> {
        let mut state = self.state();
        state.note(&cmd);
        let problem = state.bridge_problem(&cmd);
        let hangs = state.bridge_hangs;
        drop(state);
        let (ours, theirs) = duplex(64 * 1024);
        let (mut said, errors) = duplex(4096);
        let (output, input) = split(ours);
        tokio::spawn(async move {
            if let Some(problem) = problem {
                let _ = said
                    .write_all(format!("starting\n{problem}\n").as_bytes())
                    .await;
                return;
            }
            let (read, mut write) = split(theirs);
            let mut lines = BufReader::new(read).lines();
            while let Ok(Some(line)) = lines.next_line().await {
                let asked: Value = serde_json::from_str(&line).unwrap();
                let result = match asked["method"].as_str().unwrap() {
                    _ if hangs => continue,
                    "initialize" => json!({"protocolVersion": "2025-06-18"}),
                    "tools/call" => {
                        assert_eq!(asked["params"]["name"], "browser_profiles");
                        json!({"content": [{"type": "text", "text": "no profiles"}]})
                    }
                    _ => continue,
                };
                let answer = json!({"jsonrpc": "2.0", "id": asked["id"], "result": result});
                let between = r#"{"jsonrpc":"2.0","method":"notifications/message"}"#;
                let both = format!("{between}\n{answer}\n");
                if write.write_all(both.as_bytes()).await.is_err() {
                    return;
                }
            }
        });
        Ok(Talk {
            input: Box::new(input),
            output: Box::new(output),
            errors: Box::new(errors),
            program: None,
        })
    }

    fn read(&self, path: &str) -> io::Result<Vec<u8>> {
        let file = self.state().files.get(path).cloned();
        file.ok_or_else(|| io::ErrorKind::NotFound.into())
    }

    fn write(&self, path: &str, data: &[u8], private: bool) -> io::Result<()> {
        let mut state = self.state();
        state.files.insert(path.to_owned(), data.to_vec());
        if private {
            state.private.push(path.to_owned());
        }
        Ok(())
    }

    fn remove(&self, path: &str) -> io::Result<()> {
        self.state().files.remove(path);
        Ok(())
    }

    fn exists(&self, path: &str) -> bool {
        self.state().files.contains_key(path)
    }

    fn find(&self, _: &str) -> Option<String> {
        None
    }

    fn var(&self, name: &str) -> Option<String> {
        (name == "APPDATA").then(|| format!(r"{HOME}\AppData\Roaming"))
    }

    fn home(&self) -> String {
        HOME.to_owned()
    }
}

impl Keys for Machine {
    fn make<'a>(&'a self, _: &'a str) -> BoxFuture<'a, Result<Secret, String>> {
        Box::pin(async {
            let mut state = self.state();
            let n = state.keys.len() + 1;
            state.keys.insert(format!("k_n{n}"), true);
            Ok(Secret::new(format!("dbk_n{n}_{SECRET}")))
        })
    }

    fn check<'a>(&'a self, key: &'a Secret) -> BoxFuture<'a, Result<KeyState, String>> {
        Box::pin(async {
            let state = self.state();
            if state.keys_fail {
                return Err(format!("the daemon says no to {}", key.text()));
            }
            Ok(match state.keys.get(&key.id().unwrap()) {
                Some(true) => KeyState::Works,
                Some(false) => KeyState::Revoked,
                None => KeyState::Unknown,
            })
        })
    }

    fn revoke<'a>(&'a self, id: &'a str) -> BoxFuture<'a, Result<(), String>> {
        Box::pin(async {
            self.state().keys.insert(id.to_owned(), false);
            Ok(())
        })
    }
}
