//! The places that are reached through a shell: Linux itself, and a WSL distribution through `wsl.exe`.

use std::collections::HashMap;

use crate::line::{Line, WSLENV};
use crate::system::Cmd;
use crate::text::text;

/// In the skill of ours, and what makes it ours.
pub(crate) const SKILL_MARK: &str = "durablebrowsers-skill: ours";

/// Prints what a look needs as @@name=value lines, then Claude Code's config; $1 is the daemon's program.
/// Claude Code is the one a login shell finds, or one where its installers and nvm put it; never one of
/// Windows, which the PATH of WSL also holds. nvm is looked for by its folder, because a login shell that
/// is not interactive leaves most .bashrc files before the line that loads it.
pub(crate) const LOOK: &str = r#"# look
c=$(bash -lc 'command -v claude' </dev/null 2>/dev/null | tail -n 1)
case "$c" in /mnt/*|*.exe|*.cmd) c= ;; /*) ;; *) c= ;; esac
if [ -z "$c" ]; then
  for f in "$HOME"/.nvm/versions/node/*/bin/claude "$HOME/.claude/local/claude" "$HOME/.local/bin/claude"; do
    if [ -x "$f" ]; then c=$f; fi
  done
fi
echo "@@claude=$c"
echo "@@program=$(wslpath -u "$1" 2>/dev/null)"
if [ -e /proc/sys/fs/binfmt_misc/WSLInterop ] || [ -e /proc/sys/fs/binfmt_misc/WSLInterop-late ]; then echo "@@interop=1"; else echo "@@interop=0"; fi
s="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills/durablebrowsers/SKILL.md"
if [ -e "$s" ]; then if grep -q 'durablebrowsers-skill: ours' "$s"; then echo "@@skill=ours"; else echo "@@skill=other"; fi; else echo "@@skill=none"; fi
f="${CLAUDE_CONFIG_DIR:-$HOME}/.claude.json"
if [ ! -e "$f" ]; then echo "@@config=none"
elif [ ! -r "$f" ]; then echo "@@config=unreadable"
else echo "@@config"; cat "$f" || echo "@@unreadable"
fi
true
"#;

/// Runs $0 with its own folder on the PATH: a Claude Code from npm is a script that needs the node beside
/// it, and no login shell has put that there.
pub(crate) const RUN: &str = r#"# run
PATH="${0%/*}:$PATH"
export PATH
exec "$0" "$@"
"#;

/// Writes the skill from its input, unless it is there as it is or is not ours.
pub(crate) const SKILL_WRITE: &str = r#"# skill write
d="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills/durablebrowsers"
f="$d/SKILL.md"
if [ -e "$f" ] && ! grep -q 'durablebrowsers-skill: ours' "$f"; then cat >/dev/null; echo other; exit 0; fi
mkdir -p "$d" && cat >"$f.tmp" || exit 1
if cmp -s "$f.tmp" "$f"; then rm -f "$f.tmp"; echo same; exit 0; fi
mv "$f.tmp" "$f" && echo written
"#;

/// Deletes the skill when it is ours, and its folder when that is then empty.
pub(crate) const SKILL_REMOVE: &str = r#"# skill remove
d="${CLAUDE_CONFIG_DIR:-$HOME/.claude}/skills/durablebrowsers"
f="$d/SKILL.md"
if [ ! -e "$f" ]; then echo none; exit 0; fi
if ! grep -q 'durablebrowsers-skill: ours' "$f"; then echo other; exit 0; fi
rm -f "$f" && echo removed
rmdir "$d" 2>/dev/null
true
"#;

/// `wsl.exe` with its own messages in UTF-8, where it knows how.
pub(crate) fn wsl(args: &[&str]) -> Cmd {
    Cmd {
        program: "wsl.exe".to_owned(),
        args: args.iter().map(|&arg| arg.to_owned()).collect(),
        env: vec![("WSL_UTF8".to_owned(), "1".to_owned())],
        ..Cmd::default()
    }
}

/// A program in a distribution, started in the home folder without a shell.
fn inside(distro: &str, program: &str) -> Cmd {
    wsl(&["-d", distro, "--cd", "~", "--exec", program])
}

/// One of the scripts above, in a distribution or on this machine. `name` is its $0.
pub(crate) fn script(
    distro: Option<&str>,
    home: &str,
    body: &str,
    name: &str,
    args: &[String],
) -> Cmd {
    let mut cmd = match distro {
        Some(distro) => inside(distro, "sh"),
        None => Cmd {
            program: "sh".to_owned(),
            dir: Some(home.to_owned()),
            ..Cmd::default()
        },
    };
    cmd.args.extend(["-c", body, name].map(str::to_owned));
    cmd.args.extend(args.iter().cloned());
    cmd
}

/// What the script `LOOK` printed.
#[derive(Default)]
pub(crate) struct Looked {
    pub(crate) values: HashMap<String, String>,
    pub(crate) line: Option<Line>,
    pub(crate) unread: Option<String>,
}

pub(crate) fn looked(printed: &[u8]) -> Looked {
    let printed = text(printed);
    let (head, config) = match printed.split_once("@@config\n") {
        Some((head, config)) => (head, Some(config)),
        None => (printed.as_str(), None),
    };
    let mut looked = Looked::default();
    for line in head.lines() {
        if let Some((name, value)) = line
            .trim()
            .strip_prefix("@@")
            .and_then(|l| l.split_once('='))
        {
            looked
                .values
                .insert(name.to_owned(), value.trim().to_owned());
        }
    }
    let read = match (config, looked.values.get("config").map(String::as_str)) {
        (Some(config), _) if config.trim_end().ends_with("@@unreadable") => {
            Err(".claude.json could not be read".to_owned())
        }
        (Some(config), _) => Line::read(config),
        (None, Some("none")) => Ok(None),
        (None, Some(_)) => Err(".claude.json cannot be read by this user".to_owned()),
        (None, None) => Err("the look did not finish".to_owned()),
    };
    match read {
        Ok(line) => looked.line = line,
        Err(why) => looked.unread = Some(why),
    }
    looked
}

/// Starts a line in a distribution as Claude Code there would. Its values never go on a command line:
/// `wsl.exe` gets them as variables, named in the WSLENV of the Windows side without a flag, so that they
/// arrive as they are. Inside, the line's own WSLENV, or none, decides what goes on to the bridge.
pub(crate) fn bridge(distro: &str, line: &Line, outer: Option<String>) -> Result<Cmd, String> {
    let inner = line.env.get(WSLENV).map_or("", String::as_str);
    if !inner
        .chars()
        .all(|c| c.is_ascii_alphanumeric() || "_/:".contains(c))
    {
        return Err("the line's WSLENV is not a list of names: it is not run".to_owned());
    }
    let mut cmd = inside(distro, "env");
    cmd.args.push(format!("{WSLENV}={inner}"));
    cmd.args.push(line.command.clone());
    cmd.args.extend(line.args.iter().cloned());
    let outer = outer.unwrap_or_default();
    let mut names: Vec<&str> = outer.split(':').filter(|name| !name.is_empty()).collect();
    for (name, value) in line.env.iter().filter(|(name, _)| *name != WSLENV) {
        cmd.env.push((name.clone(), value.clone()));
        names.push(name);
    }
    cmd.env.push((WSLENV.to_owned(), names.join(":")));
    Ok(cmd)
}

/// Whether every variable of a line has a name that `env` and `wsl.exe` take for one.
pub(crate) fn names_fit(line: &Line) -> bool {
    line.env.keys().all(|name| {
        name.starts_with(|c: char| c.is_ascii_alphabetic() || c == '_')
            && name.chars().all(|c| c.is_ascii_alphanumeric() || c == '_')
    })
}

/// The program's path in a distribution that did not say it.
pub(crate) fn mounted(windows: &str) -> String {
    let slashes = windows.replace('\\', "/");
    match slashes.split_once(':') {
        Some((drive, rest)) if drive.len() == 1 => format!("/mnt/{}{rest}", drive.to_lowercase()),
        _ => slashes,
    }
}

/// The client label of a distribution, which names its key file: lower case, a dash for each byte that is
/// not a letter or a digit, as 1.x wrote it.
pub(crate) fn label(distro: &str) -> String {
    let lower = distro.to_lowercase();
    let plain = lower.bytes().map(|b| {
        if b.is_ascii_alphanumeric() {
            char::from(b)
        } else {
            '-'
        }
    });
    format!("claude-code-wsl-{}", plain.collect::<String>())
}

#[cfg(test)]
mod tests {
    use std::collections::BTreeMap;

    use super::*;
    use crate::line::KEY_FILE;

    #[test]
    fn a_label_is_the_one_of_1_x() {
        assert_eq!(label("Ubuntu-24.04"), "claude-code-wsl-ubuntu-24-04");
        assert_eq!(label("Ü"), "claude-code-wsl---");
    }

    #[test]
    fn a_line_runs_in_wsl_with_its_values_off_the_command_line() {
        let mut line = Line {
            command: "/mnt/c/db/durablebrowsers.exe".to_owned(),
            args: vec!["mcp".to_owned()],
            env: BTreeMap::from([
                (KEY_FILE.to_owned(), r"C:\x.key".to_owned()),
                ("OTHER".to_owned(), "hidden".to_owned()),
                (WSLENV.to_owned(), KEY_FILE.to_owned()),
            ]),
            ..Line::default()
        };
        let cmd = bridge("Ubuntu", &line, Some("CLAUDE_CONFIG_DIR/p:".to_owned())).unwrap();
        assert_eq!(
            cmd.args.join(" "),
            "-d Ubuntu --cd ~ --exec env WSLENV=DURABLEBROWSERS_KEY_FILE /mnt/c/db/durablebrowsers.exe mcp"
        );
        let handed = (
            WSLENV.to_owned(),
            "CLAUDE_CONFIG_DIR/p:DURABLEBROWSERS_KEY_FILE:OTHER".to_owned(),
        );
        assert!(cmd.env.contains(&handed));
        assert!(!format!("{cmd:?}").contains("hidden"));

        line.env.insert(WSLENV.to_owned(), "X;rm".to_owned());
        assert!(bridge("Ubuntu", &line, None).is_err());
        for name in ["-u", "A B", ""] {
            line.env = BTreeMap::from([(name.to_owned(), "x".to_owned())]);
            assert!(!names_fit(&line), "{name}");
        }
    }

    #[test]
    fn a_look_that_was_cut_off_is_not_an_empty_config() {
        assert!(looked(b"@@claude=/c\n").unread.is_some());
        assert!(looked(b"@@config=unreadable\n").unread.is_some());
        assert!(looked(b"@@config\n{}@@unreadable\n").unread.is_some());
        assert!(looked(b"@@config=none\n").unread.is_none());
        let motd = looked(b"welcome = home\n@@claude=/c\n@@config\n{}");
        assert!(motd.unread.is_none() && motd.values["claude"] == "/c");
    }

    #[test]
    fn a_program_lies_under_mnt() {
        assert_eq!(
            mounted(r"C:\Program Files\d.exe"),
            "/mnt/c/Program Files/d.exe"
        );
    }
}
