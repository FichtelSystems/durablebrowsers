//! What the installer's steps need of the computer, so that a test can play it.

use std::ffi::OsStr;
use std::path::{Path, PathBuf};
use std::time::Duration;

use serde::{Deserialize, Serialize};

pub(crate) trait System {
    /// The running programs of this person.
    fn processes(&self) -> Vec<Process>;
    /// Ends one and waits until it is gone.
    fn end(&self, process: &Process) -> Result<(), String>;
    /// Runs a program to its end: what it printed, or why it failed.
    fn run(&self, program: &Path, args: &[&OsStr], limit: Duration) -> Result<String, String>;
    /// Starts a program that lives on.
    fn start(&self, program: &Path, args: &[&str]) -> Result<(), String>;
    /// The version of the daemon of the data folder, once it proved itself.
    fn daemon(&self) -> Option<String>;
    fn now(&self) -> Duration;
    fn pause(&self, time: Duration);

    /// The values of a key of this person; `None` without the key.
    fn values(&self, key: &str) -> Result<Option<Vec<Value>>, String>;
    fn set(&self, key: &str, value: &Value) -> Result<(), String>;
    fn unset(&self, key: &str, name: &str) -> Result<(), String>;
    fn remove_key(&self, key: &str) -> Result<(), String>;
    /// Tells the programs that run that PATH is another now.
    fn environment_changed(&self);
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub(crate) struct Process {
    pub(crate) pid: u32,
    pub(crate) program: PathBuf,
    /// Without the program.
    pub(crate) args: Vec<String>,
}

/// A value of the registry as it is, whatever its type.
#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub(crate) struct Value {
    pub(crate) name: String,
    pub(crate) kind: u32,
    pub(crate) data: Vec<u8>,
}

impl Value {
    pub(crate) const TEXT: u32 = 1;
    /// Text in which Windows replaces `%NAME%`.
    pub(crate) const EXPANDED: u32 = 2;

    pub(crate) fn text(name: &str, kind: u32, text: &str) -> Self {
        let units = text.encode_utf16().chain([0]);
        Self {
            name: name.to_owned(),
            kind,
            data: units.flat_map(u16::to_le_bytes).collect(),
        }
    }

    pub(crate) fn as_text(&self) -> Option<String> {
        if self.kind != Self::TEXT && self.kind != Self::EXPANDED {
            return None;
        }
        let (pairs, _) = self.data.as_chunks();
        let units: Vec<u16> = pairs.iter().map(|pair| u16::from_le_bytes(*pair)).collect();
        let text = String::from_utf16_lossy(&units);
        Some(text.trim_end_matches('\0').to_owned())
    }
}

/// A command line as the program reads it, by the rules of Microsoft's C runtime.
#[cfg_attr(not(windows), allow(dead_code))]
pub(crate) fn split(line: &str) -> Vec<String> {
    let mut args = Vec::new();
    let mut now: Option<String> = None;
    let (mut quoted, mut slashes) = (false, 0);
    for c in line.chars() {
        if c == '\\' {
            slashes += 1;
            continue;
        }
        if slashes > 0 {
            let kept = if c == '"' { slashes / 2 } else { slashes };
            now.get_or_insert_default().push_str(&"\\".repeat(kept));
        }
        let escaped = slashes % 2 == 1;
        slashes = 0;
        match c {
            '"' if escaped => now.get_or_insert_default().push('"'),
            '"' => {
                quoted = !quoted;
                now.get_or_insert_default();
            }
            ' ' | '\t' if !quoted => args.extend(now.take()),
            _ => now.get_or_insert_default().push(c),
        }
    }
    if slashes > 0 {
        now.get_or_insert_default().push_str(&"\\".repeat(slashes));
    }
    args.extend(now);
    args
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_command_line_is_split_as_programs_do() {
        let line = r#""C:\Program Files\d.exe" serve  --data "C:\a b\\" x\"y "" \\z"#;
        let want = [
            r"C:\Program Files\d.exe",
            "serve",
            "--data",
            r"C:\a b\",
            r#"x"y"#,
            "",
            r"\\z",
        ];
        assert_eq!(split(line), want);
        assert!(split("  ").is_empty());
    }

    #[test]
    fn a_text_is_read_back_and_another_type_is_none() {
        let value = Value::text("Path", Value::EXPANDED, r"%USERPROFILE%\bin;C:\ü");
        assert_eq!(value.as_text().unwrap(), r"%USERPROFILE%\bin;C:\ü");
        let number = Value {
            name: "NoModify".into(),
            kind: 4,
            data: vec![1, 0, 0, 0],
        };
        assert_eq!(number.as_text(), None);
    }
}
