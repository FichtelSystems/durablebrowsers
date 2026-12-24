//! The real scripts and real child processes, in a home folder of the test's own. A shell script plays
//! `claude`, another one the bridge.
#![cfg(target_os = "linux")]

use std::io;
use std::os::unix::fs::PermissionsExt;
use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

use connect::{Cmd, Connector, KeyState, Keys, Os, Secret, State, System, Talk};
use futures::future::BoxFuture;

/// This machine with another home.
struct Elsewhere(String);

impl Elsewhere {
    fn moved(&self, mut cmd: Cmd) -> Cmd {
        cmd.env.push(("HOME".to_owned(), self.0.clone()));
        cmd.env
            .push(("CLAUDE_CONFIG_DIR".to_owned(), String::new()));
        cmd
    }
}

impl System for Elsewhere {
    fn windows(&self) -> bool {
        false
    }
    fn run(&self, cmd: Cmd, limit: Duration) -> BoxFuture<'_, Result<Vec<u8>, String>> {
        Os.run(self.moved(cmd), limit)
    }
    fn talk(&self, cmd: Cmd) -> Result<Talk, String> {
        Os.talk(self.moved(cmd))
    }
    fn read(&self, path: &str) -> io::Result<Vec<u8>> {
        Os.read(path)
    }
    fn write(&self, path: &str, data: &[u8], private: bool) -> io::Result<()> {
        Os.write(path, data, private)
    }
    fn remove(&self, path: &str) -> io::Result<()> {
        Os.remove(path)
    }
    fn exists(&self, path: &str) -> bool {
        Os.exists(path)
    }
    fn find(&self, _: &str) -> Option<String> {
        None
    }
    fn var(&self, _: &str) -> Option<String> {
        None
    }
    fn home(&self) -> String {
        self.0.clone()
    }
}

struct OneKey;

impl Keys for OneKey {
    fn make<'a>(&'a self, _: &'a str) -> BoxFuture<'a, Result<Secret, String>> {
        Box::pin(async { Ok(Secret::new("dbk_a_s3cret")) })
    }
    fn check<'a>(&'a self, _: &'a Secret) -> BoxFuture<'a, Result<KeyState, String>> {
        Box::pin(async { Ok(KeyState::Works) })
    }
    fn revoke<'a>(&'a self, _: &'a str) -> BoxFuture<'a, Result<(), String>> {
        Box::pin(async { Ok(()) })
    }
}

/// Needs the program beside it, as the script of npm needs its node.
const CLAUDE: &str = r#"#!/bin/sh
node-beside || exit 9
if [ "$2" = remove ]; then echo '{}' >"$HOME/.claude.json"; exit 0; fi
[ "$*" = "mcp add --scope user durablebrowsers --env $7 -- $9 mcp --client claude-code" ] || { echo "asked: $*" >&2; exit 1; }
printf '{"mcpServers":{"durablebrowsers":{"type":"stdio","command":"%s","args":["mcp","--client","claude-code"],"env":{"%s":"%s"}}}}' "$9" "${7%%=*}" "${7#*=}" >"$HOME/.claude.json"
"#;

const BRIDGE: &str = r#"#!/bin/sh
grep -q '^dbk_a_' "$DURABLEBROWSERS_KEY_FILE" || { echo "no key" >&2; exit 1; }
[ -e "$HOME/broken" ] && { echo "the daemon is away" >&2; exit 1; }
read -r hello
echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18"}}'
read -r ready
read -r call
case "$call" in *browser_profiles*) echo '{"jsonrpc":"2.0","id":2,"result":{"content":[]}}' ;; esac
cat >/dev/null
"#;

fn program(path: &Path, text: &str) {
    std::fs::create_dir_all(path.parent().unwrap()).unwrap();
    std::fs::write(path, text).unwrap();
    std::fs::set_permissions(path, PermissionsExt::from_mode(0o755)).unwrap();
}

#[tokio::test]
async fn a_linux_machine_is_set_up_and_cleared() {
    let folder = tempfile::tempdir().unwrap();
    let home = folder.path().join("my home");
    let node = home.join(".nvm/versions/node/v24/bin");
    program(&node.join("claude"), CLAUDE);
    program(&node.join("node-beside"), "#!/bin/sh\n");
    // The login shell finds nothing, as with an nvm that only interactive shells load.
    std::fs::write(home.join(".bash_profile"), "echo hello\nPATH=/nowhere\n").unwrap();
    let bridge = home.join("durablebrowsers");
    program(&bridge, BRIDGE);
    let data = home.join(".durablebrowsers");
    let system = Arc::new(Elsewhere(home.to_string_lossy().into_owned()));
    let connector = Connector::new(system, Arc::new(OneKey), &bridge, &data);

    assert_eq!(connector.places().await[0].state, State::Missing);
    let did = connector.connect("linux").await.unwrap();
    assert_eq!(did.len(), 4, "{did:?}");
    let key = data.join("clients/claude-code.key");
    let mode = std::fs::metadata(&key).unwrap().permissions().mode();
    assert_eq!(mode & 0o777, 0o600);
    let skill = home.join(".claude/skills/durablebrowsers/SKILL.md");
    assert!(skill.exists());
    assert_eq!(connector.places().await[0].state, State::Connected);
    let again = connector.connect("linux").await.unwrap();
    assert_eq!(again[0], "everything was in place", "{again:?}");

    std::fs::write(home.join("broken"), "").unwrap();
    let error = connector.connect("linux").await.unwrap_err().to_string();
    assert!(error.contains("(it said: the daemon is away)"), "{error}");
    assert!(
        key.exists() && skill.exists(),
        "nothing of a machine that was set up is undone"
    );

    assert_eq!(connector.remove("linux").await.unwrap().len(), 3);
    assert!(!key.exists() && !skill.parent().unwrap().exists());
    assert_eq!(connector.places().await[0].state, State::Missing);
}

#[tokio::test]
async fn a_program_that_does_not_end_is_ended() {
    let sleep = |script: &str| Cmd {
        program: "sh".to_owned(),
        args: vec!["-c".to_owned(), script.to_owned()],
        ..Cmd::default()
    };
    let limit = Duration::from_millis(300);
    let error = Os.run(sleep("exec sleep 60"), limit).await.unwrap_err();
    assert!(error.contains("did not end"), "{error}");
    let error = Os
        .run(
            sleep("echo first >&2; echo last >&2; exit 3"),
            Duration::from_secs(20),
        )
        .await
        .unwrap_err();
    assert_eq!(error, "sh failed: last");
}
