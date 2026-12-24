//! The line of durablebrowsers in Claude Code's config: reading it, writing it, whose it is, what is wrong.

use std::collections::BTreeMap;

use serde::Deserialize;
use serde_json::Value;

use crate::text::{file_name, same_path};

pub(crate) const SERVER: &str = "durablebrowsers";
pub(crate) const KEY_FILE: &str = "DURABLEBROWSERS_KEY_FILE";
pub(crate) const WSLENV: &str = "WSLENV";
const KEY: &str = "DURABLEBROWSERS_KEY";

#[derive(Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub(crate) struct Line {
    #[serde(rename = "type")]
    pub(crate) kind: String,
    pub(crate) command: String,
    pub(crate) args: Vec<String>,
    pub(crate) env: BTreeMap<String, String>,
    pub(crate) url: String,
}

/// What a right line of ours holds in one place.
pub(crate) struct Wanted {
    /// Paths of the daemon's own machine are compared as Windows does.
    pub(crate) windows: bool,
    pub(crate) wsl: bool,
    pub(crate) program: String,
    pub(crate) key_file: String,
    /// The data folder, when it is not the usual one.
    pub(crate) data: Option<String>,
    pub(crate) label: String,
}

impl Wanted {
    pub(crate) fn line(&self) -> Line {
        let mut args = vec!["mcp".to_owned()];
        if let Some(data) = &self.data {
            args.extend(["--data".to_owned(), data.clone()]);
        }
        args.extend(["--client".to_owned(), self.label.clone()]);
        let mut env = BTreeMap::from([(KEY_FILE.to_owned(), self.key_file.clone())]);
        if self.wsl {
            // Without a flag the Windows path of the key file reaches the bridge as it is.
            env.insert(WSLENV.to_owned(), KEY_FILE.to_owned());
        }
        Line {
            command: self.program.clone(),
            args,
            env,
            ..Line::default()
        }
    }

    /// Ours is a line with our key file, or one of our program that lost its key file. One with another key
    /// file or data folder belongs to another daemon or to a person.
    pub(crate) fn is_ours(&self, line: &Line) -> bool {
        if !line.is_program() {
            return false;
        }
        if let Some(file) = line.env.get(KEY_FILE) {
            return same_path(self.windows, file, &self.key_file);
        }
        let name = file_name(&line.command).to_lowercase();
        name.strip_suffix(".exe").unwrap_or(&name) == SERVER
            && line.args.first().is_some_and(|first| first == "mcp")
            && !line.env.contains_key(KEY)
            && self.data_fits(line)
    }

    /// What keeps a line of ours from working, as far as reading it tells.
    pub(crate) fn wrong(&self, line: &Line) -> Option<String> {
        if !same_path(self.windows, &line.command, &self.program) {
            return Some(format!(
                "its line starts {}, but durablebrowsers is {}",
                line.command, self.program
            ));
        }
        if line.args.first().is_none_or(|first| first != "mcp") {
            return Some("its line does not start the bridge (`mcp`)".to_owned());
        }
        if !self.data_fits(line) {
            return Some("its line names another data folder".to_owned());
        }
        if !line.env.contains_key(KEY_FILE) {
            return Some("its line names no key file".to_owned());
        }
        let handed_on = |list: &String| {
            list.split(':')
                .any(|name| name.strip_suffix("/w").unwrap_or(name) == KEY_FILE)
        };
        if self.wsl && !line.env.get(WSLENV).is_some_and(handed_on) {
            return Some("its line does not hand the key file on to Windows (WSLENV)".to_owned());
        }
        None
    }

    fn data_fits(&self, line: &Line) -> bool {
        let at = line.args.iter().position(|arg| arg == "--data");
        let named = at.map(|at| line.args.get(at + 1).map_or("", String::as_str));
        match (named, &self.data) {
            (None, None) => true,
            (Some(named), Some(data)) => same_path(self.windows, named, data),
            _ => false,
        }
    }
}

impl Line {
    /// The line in Claude Code's config; an empty config has none.
    pub(crate) fn read(config: &str) -> Result<Option<Line>, String> {
        if config.trim().is_empty() {
            return Ok(None);
        }
        let config: Value = serde_json::from_str(config)
            .map_err(|e| format!(".claude.json is not JSON (line {})", e.line()))?;
        let Some(line) = config.get("mcpServers").and_then(|all| all.get(SERVER)) else {
            return Ok(None);
        };
        Ok(Some(Line::deserialize(line).unwrap_or_else(|_| Line {
            kind: "unknown".to_owned(),
            ..Line::default()
        })))
    }

    /// Whether Claude Code starts a program for it.
    pub(crate) fn is_program(&self) -> bool {
        !self.command.is_empty() && (self.kind.is_empty() || self.kind == "stdio")
    }

    /// The names of its variables that are not ours. Their values may be secrets.
    pub(crate) fn extra(&self) -> Vec<&str> {
        self.env
            .keys()
            .map(String::as_str)
            .filter(|name| *name != KEY_FILE && *name != WSLENV)
            .collect()
    }

    /// Whether nothing in it may be a secret, so that it can stand on a command line.
    pub(crate) fn plain(&self) -> bool {
        self.is_program()
            && self.extra().is_empty()
            && !self.args.iter().chain(self.env.values()).any(secret_like)
    }

    /// The arguments with which `claude` adds it.
    pub(crate) fn add(&self) -> Vec<String> {
        let mut args: Vec<String> = ["mcp", "add", "--scope", "user", SERVER]
            .map(str::to_owned)
            .into();
        for (name, value) in &self.env {
            args.extend(["--env".to_owned(), format!("{name}={value}")]);
        }
        args.extend(["--".to_owned(), self.command.clone()]);
        args.extend(self.args.iter().cloned());
        args
    }

    /// The line as one text, with whatever may be a secret hidden.
    pub(crate) fn display(&self) -> String {
        if !self.is_program() {
            // An address may carry a login or a token.
            let bare = self.url.split(['?', '#']).next().unwrap_or_default();
            return match (bare.is_empty(), bare.contains('@') || secret_like(bare)) {
                (true, _) => format!("({})", self.kind),
                (_, true) => "(an address with a login)".to_owned(),
                _ => bare.to_owned(),
            };
        }
        let mut words = Vec::new();
        for (name, value) in &self.env {
            let known = (name == KEY_FILE || name == WSLENV) && !secret_like(value);
            words.push(format!("{name}={}", if known { value } else { "***" }));
        }
        words.push(self.command.clone());
        for arg in &self.args {
            words.push(if secret_like(arg) { "***" } else { arg }.to_owned());
        }
        words.join(" ")
    }
}

pub(crate) fn remove() -> Vec<String> {
    ["mcp", "remove", "--scope", "user", SERVER]
        .map(str::to_owned)
        .into()
}

fn secret_like(word: impl AsRef<str>) -> bool {
    let word = word.as_ref();
    word.contains("dbk_") || word.to_lowercase().contains("bearer")
}

#[cfg(test)]
mod tests {
    use super::*;

    fn wanted() -> Wanted {
        Wanted {
            windows: true,
            wsl: false,
            program: r"C:\db\durablebrowsers.exe".to_owned(),
            key_file: r"C:\data\clients\claude-code.key".to_owned(),
            data: None,
            label: "claude-code".to_owned(),
        }
    }

    #[test]
    fn a_line_of_another_daemon_is_not_ours() {
        let mut line = wanted().line();
        assert!(wanted().is_ours(&line));
        assert!(wanted().wrong(&line).is_none());
        line.env
            .insert(KEY_FILE.to_owned(), r"D:\mine.key".to_owned());
        assert!(!wanted().is_ours(&line));
        line.env.clear();
        assert!(wanted().is_ours(&line));
        line.env.insert(KEY.to_owned(), "dbk_a_b".to_owned());
        assert!(!wanted().is_ours(&line));
    }

    #[test]
    fn a_line_is_shown_without_its_secrets() {
        let config = r#"{"mcpServers":{"durablebrowsers":{"command":"x","args":["--h","Bearer abc"],
            "env":{"DURABLEBROWSERS_KEY":"dbk_a_b","TOKEN":"t"}}}}"#;
        let line = Line::read(config).unwrap().unwrap();
        assert_eq!(
            line.display(),
            "DURABLEBROWSERS_KEY=*** TOKEN=*** x --h ***"
        );
        assert!(!line.plain());
        let config =
            r#"{"mcpServers":{"durablebrowsers":{"type":"http","url":"http://h/mcp?key=abc"}}}"#;
        assert_eq!(
            Line::read(config).unwrap().unwrap().display(),
            "http://h/mcp"
        );
    }
}
