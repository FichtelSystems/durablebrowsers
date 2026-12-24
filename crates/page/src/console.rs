//! What a page logged and threw, and what the browser itself says about it, from its first moment on.

pub(crate) mod feed;

use std::str::FromStr;
use std::time::{Duration, Instant};

use cdp::{Event, Session};
use serde::Deserialize;
use serde_json::{Value, json};

use crate::eval::remote::{ADDRESS, Remote, SHOW, Shown, Thrown, Trace, line};
use crate::{Error, Kind, Page, Result, bare};
pub use feed::Logged;
use feed::{Feed, ago};

const ENTRIES: usize = 200;
const BYTES: usize = 64 << 10;
const TEXT: usize = 1000;
/// How many of the newest lines a repeated one is looked for in.
const REPEATS: usize = 8;
/// How many objects are asked for in full between two reads: a page that logs in a loop costs no more.
const OBJECTS: usize = 50;

pub(crate) struct State {
    feed: Feed<Line>,
    objects: usize,
}

impl Default for State {
    fn default() -> State {
        State {
            feed: Feed::new(ENTRIES, BYTES),
            objects: OBJECTS,
        }
    }
}

struct Line {
    level: Level,
    text: String,
    /// Address and line of the script, "" when it is none.
    source: String,
    count: usize,
    at: Instant,
    /// Of an error nobody caught, by which it is taken back when somebody does later.
    exception: Option<i64>,
    /// Its text is about to be told in full.
    partial: bool,
    revoked: bool,
    /// Chrome's own advice, which only `debug` asks for.
    advice: bool,
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub enum Level {
    Debug,
    Log,
    Info,
    Warn,
    Error,
}

impl Level {
    pub fn as_str(self) -> &'static str {
        match self {
            Level::Debug => "debug",
            Level::Log => "log",
            Level::Info => "info",
            Level::Warn => "warn",
            Level::Error => "error",
        }
    }
}

impl FromStr for Level {
    type Err = Error;

    fn from_str(text: &str) -> Result<Level> {
        Ok(match text {
            "debug" => Level::Debug,
            "log" => Level::Log,
            "info" => Level::Info,
            "warn" | "warning" => Level::Warn,
            "error" => Level::Error,
            _ => {
                return Err(Error::new(
                    Kind::Argument,
                    "level is one of debug, log, info, warn, error",
                ));
            }
        })
    }
}

/// Which messages to read.
#[derive(Clone, Debug, Default)]
pub struct ConsoleLook {
    /// This level and worse.
    pub level: Option<Level>,
    /// Only messages with this text, in any case.
    pub text: Option<String>,
    /// Entries after this number; without it, after the last read.
    pub since: Option<usize>,
    /// 0 for the usual 50, at most 200.
    pub limit: usize,
}

impl Page {
    /// What the page logged and threw since the last read, or since a number.
    pub fn console(&self, look: &ConsoleLook) -> Logged {
        let text = look.text.as_deref().unwrap_or_default().to_lowercase();
        let book = self.book();
        let mut state = self.parts().console.lock();
        state.objects = OBJECTS;
        state.feed.read(
            look.since,
            look.limit,
            |line| {
                !line.revoked
                    && (!line.advice || look.level == Some(Level::Debug))
                    && look.level.is_none_or(|level| line.level >= level)
                    && (text.is_empty()
                        || book.scrub_stored(&line.text).to_lowercase().contains(&text))
            },
            |line| {
                let mut out = format!("{} {}", line.level.as_str(), ago(line.at.elapsed()));
                if line.count > 1 {
                    out.push_str(&format!(" ×{}", line.count));
                }
                out.push_str(&format!(" · {}", line.text));
                if !line.source.is_empty() {
                    out.push_str(&format!(" · {}", line.source));
                }
                // A password may have been typed since.
                self.scrub(&out)
            },
        )
    }
}

/// Registers handlers, before anything is enabled.
pub(crate) fn listen(page: &Page) {
    hear(page, page.session());
}

/// Asks the browser for what the handlers need: it tells also what was logged before.
pub(crate) async fn enable(page: &Page) -> Result<()> {
    tell(page.session()).await
}

/// A frame of another process can be reached.
pub(crate) async fn frame_attached(page: &Page, session: &Session) -> Result<()> {
    hear(page, session);
    tell(session).await
}

async fn tell(session: &Session) -> Result<()> {
    session.tell("Runtime.enable", ()).await?;
    session.tell("Log.enable", ()).await?;
    Ok(())
}

fn hear(page: &Page, session: &Session) {
    type Handle = fn(&Page, &Session, &Event);
    let handlers: [(&str, Handle); 4] = [
        ("Runtime.consoleAPICalled", logged),
        ("Runtime.exceptionThrown", thrown),
        ("Runtime.exceptionRevoked", revoked),
        ("Log.entryAdded", noted),
    ];
    for (event, handle) in handlers {
        let (weak, of) = (page.weak(), session.clone());
        session
            .on(event, move |e| {
                if let Some(page) = weak.get() {
                    handle(&page, &of, &e);
                }
            })
            .keep();
    }
}

fn logged(page: &Page, session: &Session, e: &Event) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Called {
        r#type: String,
        #[serde(default)]
        args: Vec<Remote>,
        stack_trace: Option<Trace>,
    }
    let Some(called) = e.read::<Called>() else {
        return;
    };
    let level = match called.r#type.as_str() {
        "clear" | "endGroup" | "profile" | "profileEnd" => return,
        "debug" => Level::Debug,
        "info" => Level::Info,
        "warning" => Level::Warn,
        "error" | "assert" => Level::Error,
        _ => Level::Log,
    };
    let front = match called.r#type.as_str() {
        "assert" => "Assertion failed: ",
        _ => "",
    };
    let texts: Vec<String> = called.args.iter().map(Remote::text).collect();
    let frame = called
        .stack_trace
        .and_then(|t| t.call_frames.into_iter().next());
    let source = frame.map_or_else(String::new, |f| place(page, &f.url, f.line_number + 1));
    let mut new = Line::new(level, message(page, front, &texts), source);

    let partial: Vec<usize> = (0..called.args.len())
        .filter(|i| called.args[*i].is_partial())
        .collect();
    let mut state = page.parts().console.lock();
    new.partial = !partial.is_empty() && state.objects > 0;
    if !new.partial {
        state.add(new);
        return;
    }
    state.objects -= 1;
    let number = state.add(new);
    drop(state);
    let (weak, session) = (page.weak(), session.clone());
    tokio::spawn(async move {
        let mut texts = texts;
        for i in partial {
            if let Some(whole) = whole(&session, &called.args[i]).await {
                texts[i] = whole;
            }
        }
        let Some(page) = weak.get() else { return };
        let text = message(&page, front, &texts);
        let mut state = page.parts().console.lock();
        if let Some(line) = state.feed.get(number) {
            line.text = text;
            line.partial = false;
        }
    });
}

/// The arguments of a message as its line. Each loses its secrets on its own first, where Chrome cut it.
fn message(page: &Page, front: &str, texts: &[String]) -> String {
    let book = page.book();
    // More than one line can show is not even looked at.
    let mut left = 8 * TEXT;
    let mut shown = Vec::new();
    for text in texts {
        if left == 0 {
            break;
        }
        let text = book.scrub_start(text, left.min(TEXT));
        left = left.saturating_sub(text.len() + 1);
        shown.push(text);
    }
    let texts = shown;
    line(&book, &format!("{front}{}", formatted(&texts)), TEXT)
}

/// An object in full. It changes nothing in the page: what would is refused by Chrome.
async fn whole(session: &Session, object: &Remote) -> Option<String> {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Answer {
        result: Remote,
        exception_details: Option<Value>,
    }
    let answer: Answer = session
        .call_within(
            Duration::from_secs(5),
            "Runtime.callFunctionOn",
            json!({
                "objectId": object.object_id,
                "functionDeclaration": SHOW,
                "arguments": [{"value": "look"}, {"value": TEXT}],
                "returnByValue": true,
                "silent": true,
                "throwOnSideEffect": true,
            }),
        )
        .await
        .ok()?;
    if answer.exception_details.is_some() {
        return None;
    }
    let shown: Shown = serde_json::from_value(answer.result.value?).ok()?;
    Some(if shown.length > shown.text.chars().count() {
        format!("{}…", shown.text)
    } else {
        shown.text
    })
}

/// The arguments of one message as its line: `%s` and its like are filled in, `%c` is only colour.
fn formatted(texts: &[String]) -> String {
    let Some((first, rest)) = texts.split_first() else {
        return String::new();
    };
    let mut rest = rest.iter();
    let mut out = String::new();
    let mut chars = first.chars().peekable();
    while let Some(c) = chars.next() {
        let kind = chars.peek().copied();
        match (c, kind) {
            ('%', Some('%')) => out.push('%'),
            ('%', Some('c')) if rest.len() > 0 => {
                rest.next();
            }
            ('%', Some('s' | 'd' | 'i' | 'f' | 'o' | 'O')) if rest.len() > 0 => {
                out.push_str(rest.next().map_or("", String::as_str));
            }
            _ => {
                out.push(c);
                continue;
            }
        }
        chars.next();
    }
    for text in rest {
        out.push(' ');
        out.push_str(text);
    }
    out
}

fn thrown(page: &Page, _session: &Session, e: &Event) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Threw {
        exception_details: Thrown,
    }
    let Some(Threw {
        exception_details: thrown,
    }) = e.read::<Threw>()
    else {
        return;
    };
    let (message, places) = thrown.read();
    let text = if thrown.exception.is_some() {
        format!("{} {message}", thrown.text)
    } else {
        message
    };
    let source = if let Some(at) = places.first() {
        place(page, &at.address, at.line)
    } else {
        let frame = thrown
            .stack_trace
            .as_ref()
            .and_then(|t| t.call_frames.first());
        match frame {
            Some(frame) => place(page, &frame.url, frame.line_number + 1),
            None => place(page, &thrown.url, thrown.line_number + 1),
        }
    };
    let mut new = Line::new(Level::Error, line(&page.book(), &text, TEXT), source);
    new.exception = Some(thrown.exception_id);
    page.parts().console.lock().add(new);
}

/// A promise's error was caught after all.
fn revoked(page: &Page, _session: &Session, e: &Event) {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Revoked {
        exception_id: i64,
    }
    let Some(revoked) = e.read::<Revoked>() else {
        return;
    };
    let mut state = page.parts().console.lock();
    let line = state
        .feed
        .unseen()
        .find(|line| line.exception == Some(revoked.exception_id));
    if let Some(line) = line {
        line.revoked = true;
    }
}

/// What the browser says itself: a request that failed, a policy that refused something.
fn noted(page: &Page, _session: &Session, e: &Event) {
    #[derive(Deserialize)]
    struct Added {
        entry: Entry,
    }
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Entry {
        level: String,
        text: String,
        #[serde(default)]
        url: String,
        line_number: Option<usize>,
    }
    let Some(Added { entry }) = e.read::<Added>() else {
        return;
    };
    let level = match entry.level.as_str() {
        "verbose" => Level::Debug,
        "warning" => Level::Warn,
        "error" => Level::Error,
        _ => Level::Info,
    };
    let source = match entry.line_number {
        Some(n) => place(page, &entry.url, n + 1),
        None => line(&page.book(), &bare(&entry.url), ADDRESS),
    };
    let mut new = Line::new(level, line(&page.book(), &entry.text, TEXT), source);
    new.advice = level == Level::Debug;
    page.parts().console.lock().add(new);
}

/// `address:line`, "" for a script that is in no file.
fn place(page: &Page, address: &str, number: usize) -> String {
    if address.is_empty() || address == crate::eval::remote::ANONYMOUS {
        return String::new();
    }
    let address = line(&page.book(), &bare(address), ADDRESS);
    format!("{address}:{number}")
}

impl Line {
    fn new(level: Level, text: String, source: String) -> Line {
        Line {
            level,
            text,
            source,
            count: 1,
            at: Instant::now(),
            exception: None,
            partial: false,
            revoked: false,
            advice: false,
        }
    }
}

impl State {
    /// Adds a line, or counts it where it stands already and nobody has read it.
    fn add(&mut self, new: Line) -> usize {
        if !new.partial {
            let known = self.feed.unseen().take(REPEATS).find(|line| {
                !line.partial
                    && !line.revoked
                    && line.level == new.level
                    && line.text == new.text
                    && line.source == new.source
            });
            if let Some(known) = known {
                known.count += 1;
                known.at = new.at;
                return 0;
            }
        }
        let size = new.text.len() + new.source.len() + 48;
        self.feed.add(new, size).0
    }
}

#[cfg(test)]
mod tests;
