//! The end of what a browser writes to its stderr. Until it answers it has loaded no page, and every line
//! is kept as it is. After that only Chrome's own warnings and errors are, without addresses and secrets:
//! a page writes there too.

use std::collections::VecDeque;
use std::io::{BufRead, BufReader, Read};
use std::time::Duration;

use parking_lot::Mutex;
use tokio::sync::watch;

const LINES: usize = 12;
const LINE: usize = 240;

pub(crate) struct Said {
    pid: u32,
    state: Mutex<State>,
    over: watch::Sender<bool>,
}

#[derive(Default)]
struct State {
    lines: VecDeque<String>,
    answered: bool,
}

impl Said {
    pub(crate) fn new(pid: u32) -> Said {
        Said {
            pid,
            state: Mutex::default(),
            over: watch::Sender::new(false),
        }
    }

    /// Reads to the end, on a thread of the caller's.
    pub(crate) fn read(&self, from: impl Read) {
        let mut from = BufReader::new(from);
        let mut line = Vec::new();
        while from.read_until(b'\n', &mut line).is_ok_and(|n| n > 0) {
            self.add(&String::from_utf8_lossy(&line));
            line.clear();
        }
        self.over.send_replace(true);
    }

    /// The browser answered: it may load pages from now on.
    pub(crate) fn answered(&self) {
        self.state.lock().answered = true;
    }

    /// Waits a moment for the last lines of a browser that ended.
    pub(crate) async fn settle(&self) {
        let mut over = self.over.subscribe();
        let _ = tokio::time::timeout(Duration::from_millis(300), over.wait_for(|over| *over)).await;
    }

    fn add(&self, line: &str) {
        // A Linux without a desktop has no bus; Chrome runs well without it and says so in many lines.
        if line.contains(":ERROR:dbus/") {
            return;
        }
        let mut state = self.state.lock();
        let line = if state.answered {
            clean(line, self.pid)
        } else {
            Some(line.trim().to_string()).filter(|line| !line.is_empty())
        };
        let Some(mut line) = line else { return };
        if line.len() > LINE {
            line.truncate(line.floor_char_boundary(LINE));
            line.push('…');
        }
        state.lines.push_back(line);
        if state.lines.len() > LINES {
            state.lines.pop_front();
        }
    }

    pub(crate) fn text(&self) -> String {
        let state = self.state.lock();
        state
            .lines
            .iter()
            .map(String::as_str)
            .collect::<Vec<_>>()
            .join("\n")
    }
}

/// `[pid:tid:1206/101112.131415:ERROR:some_file.cc:12] text`, from the browser itself and no page's console.
fn clean(line: &str, pid: u32) -> Option<String> {
    let line = line.trim();
    let (head, text) = line.strip_prefix('[')?.split_once("] ")?;
    let mut fields = head.split(':');
    let own = fields.next()?.parse() == Ok(pid);
    let level = fields.nth(2)?;
    let source = fields.next()?;
    let kept = matches!(level, "WARNING" | "ERROR" | "FATAL");
    if !own || !kept || line.contains("CONSOLE") {
        return None;
    }
    let mut words = Vec::new();
    // "password: x", "password = x"
    let (mut named, mut hide) = (false, false);
    for word in text.split_whitespace() {
        let name = word.trim_end_matches([':', '=']);
        let opens = name.len() < word.len();
        if hide && !name.is_empty() {
            words.push("…".to_string());
            (named, hide) = (false, false);
            continue;
        }
        named = is_secret(name) || name.is_empty() && named;
        hide = named && opens;
        words.push(hidden(word));
    }
    Some(format!("[{level}:{source}] {}", words.join(" ")))
}

/// The word without what names a site, an address or a secret.
fn hidden(word: &str) -> String {
    let core = word.trim_matches(|c: char| "\"'()[]{}<>,;.".contains(c));
    if let Some(at) = core.find(['=', ':'])
        && at + 1 < core.len()
        && (is_secret(&core[..at]) || is_scheme(&core[..at]))
    {
        return format!("{}…", &core[..=at]);
    }
    let host = core.split(['/', ':', '?']).next().unwrap_or_default();
    if is_host(host) || core.contains("://") {
        return "…".to_string();
    }
    word.to_string()
}

/// A letter alone is a drive of Windows.
fn is_scheme(name: &str) -> bool {
    name.len() > 1
        && name.starts_with(|c: char| c.is_ascii_alphabetic())
        && name
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b"+.-".contains(&b))
}

fn is_host(text: &str) -> bool {
    text.split('.').count() > 1
        && text.split('.').all(|label| {
            !label.is_empty()
                && label
                    .bytes()
                    .all(|b| b.is_ascii_alphanumeric() || b == b'-')
        })
}

fn is_secret(name: &str) -> bool {
    let name = name.to_ascii_lowercase();
    [
        "token", "secret", "passw", "auth", "cookie", "session", "key",
    ]
    .iter()
    .any(|part| name.contains(part))
}

#[cfg(test)]
mod tests {
    use super::*;

    fn log(text: &str) -> String {
        format!("[7:12:1206/101112.131415:ERROR:network_service.cc:12] {text}\n")
    }

    #[test]
    fn before_the_first_answer_every_line_is_kept() {
        let said = Said::new(7);
        said.add("[7:12:1206/101112.131415:ERROR:dbus/bus.cc:405] Failed to connect to the bus");
        said.read("error while loading shared libraries: libnss3.so\n\n".as_bytes());
        assert_eq!(
            said.text(),
            "error while loading shared libraries: libnss3.so"
        );
    }

    #[test]
    fn after_it_only_chromes_own_errors_are() {
        let said = Said::new(7);
        said.answered();
        said.add("a page's line");
        said.add(
            "[8:12:1206/101112.131415:ERROR:x.cc:1] another process, or a page that plays one",
        );
        said.add("[7:12:1206/101112.131415:INFO:CONSOLE:1] \"first-secret\"");
        said.add("[7:12:1206/101112.131415:INFO:x.cc:1] only news");
        assert_eq!(said.text(), "");
        said.add(&log("the disk is full (28)"));
        assert_eq!(
            said.text(),
            "[ERROR:network_service.cc] the disk is full (28)"
        );
    }

    #[test]
    fn addresses_and_secrets_are_cut() {
        for (text, gone) in [
            ("handshake with https://shop.test/a?b=1 failed", "shop"),
            ("lookup of shop.test: failed", "shop"),
            ("connect to 10.1.2.3:443 failed", "10.1"),
            ("data:text/plain,fourth refused", "fourth"),
            ("password: hunter2 refused", "hunter2"),
            ("token = hunter2 refused", "hunter2"),
            ("api_key=hunter2 refused", "hunter2"),
        ] {
            let line = clean(&log(text), 7).unwrap();
            assert!(!line.contains(gone), "{line}");
            assert!(line.ends_with("ed"), "{line}");
        }
        let path = r"cannot open C:\data\p_1\Local for writing";
        assert!(clean(&log(path), 7).unwrap().ends_with(path));
    }

    #[test]
    fn it_stays_short() {
        let said = Said::new(7);
        for i in 0..100 {
            said.add(&format!("{i} {}", "ä".repeat(300)));
        }
        assert_eq!(said.text().lines().count(), LINES);
        assert!(said.text().lines().all(|line| line.len() <= LINE + 3));
    }
}
