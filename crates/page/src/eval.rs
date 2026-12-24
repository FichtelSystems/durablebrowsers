//! The agent's own scripts. They run in the page's own world, where the page's variables and functions are.

pub(crate) mod remote;
mod shape;

use std::time::Duration;

use cdp::Session;
use serde::Deserialize;
use serde_json::{Value, json};
use tokio::time::Instant;

use crate::error::fail;
use crate::refs::Element;
use crate::secret::FILLED;
use crate::world::{World, gone};
use crate::{Error, Kind, Page, Result, clean};
use remote::{ANONYMOUS, Remote, SHOW, Shown, Thrown};
use shape::{NO_CODE_AFTER, is_whole, without_comments};

/// How many characters of an answer are kept for reading on.
const KEEP: usize = 256 << 10;
const PART: usize = 4000;
const MOST: usize = 20_000;
/// How long a page that ran a script over its time has to show that it is not busy.
const PROBE: Duration = Duration::from_secs(1);
const WITH_REF: &str =
    "threw: with a ref, give a function that takes the element: (el) => el.value";

#[derive(Default)]
pub(crate) struct State {
    last: Option<Last>,
}

struct Last {
    text: String,
    threw: bool,
}

/// A part of what a script answered, or what it threw.
#[derive(Clone, Debug, PartialEq)]
pub struct Evaluated {
    pub text: String,
    /// Where the rest begins, for [`Page::evaluated`].
    pub next: Option<usize>,
    pub threw: bool,
}

#[derive(Deserialize)]
#[serde(rename_all = "camelCase")]
struct Answer {
    #[serde(default)]
    result: Remote,
    exception_details: Option<Thrown>,
}

/// One script on its way: where it runs, and until when.
struct Run<'a> {
    page: &'a Page,
    world: &'a World,
    session: Session,
    script: &'a str,
    limit: Duration,
    end: Instant,
}

/// Why a script has no value.
enum Failed {
    /// It threw: that is an answer.
    Threw(String),
    /// Its time is up, and Chrome has stopped it.
    Stopped,
    /// Its time is up, and the page is not busy. It is left alone: an order to end the script would end the
    /// next one of the page's own.
    Waits,
    /// Its time is up, and it still runs.
    Runs,
    Error(Error),
}

impl From<Error> for Failed {
    fn from(e: Error) -> Failed {
        Failed::Error(e)
    }
}

impl Page {
    /// Runs a script and answers with its value as text: an expression, statements, or a function, which is
    /// called (with the element of `r`, when there is one); a promise is waited for. At `limit` it is given
    /// up. The answer is cut at `max` characters, 0 for the usual 4000.
    pub async fn evaluate(
        &self,
        script: &str,
        r: Option<&str>,
        limit: Duration,
        max: usize,
    ) -> Result<Evaluated> {
        if script.trim().is_empty() {
            fail!(Argument, "the script is empty");
        }
        let book = self.book();
        if book.filled() {
            fail!(Refused, "{FILLED}");
        }
        let element = match r {
            Some(r) => Some((r, self.element(r)?)),
            None => None,
        };
        self.no_dialog()?;
        book.scripting()?;
        self.parts().eval.lock().last = None;

        let world = self.world("eval");
        let run = Run {
            page: self,
            world: &world,
            session: element.as_ref().map_or_else(
                || self.session().clone(),
                |(_, element)| element.frame.session.clone(),
            ),
            script: script.trim_end(),
            limit,
            end: Instant::now() + limit,
        };
        let value = async {
            match &element {
                Some((r, element)) => run.on(r, element).await,
                None => run.alone().await,
            }
        };
        let (text, threw) = match self.unless_dialog(value).await {
            Ok(Ok(text)) => (text, false),
            Ok(Err(Failed::Threw(text))) => (text, true),
            Ok(Err(Failed::Stopped)) => return Err(run.stopped()),
            Ok(Err(Failed::Waits)) => {
                return Err(run.late(
                    "did not finish in",
                    "a promise it waits for has not settled; give a longer timeout, or do not wait for it",
                ));
            }
            Ok(Err(Failed::Runs)) => return Err(run.stop().await),
            Ok(Err(Failed::Error(e))) => return Err(e),
            Err(dialog) => return Err(dialog.during("the script waits")),
        };
        self.parts().eval.lock().last = Some(Last {
            text: book.scrub_cut(&text),
            threw,
        });
        self.evaluated(0, max)
    }

    /// A part of what the last script answered, from a character on: the script does not run again.
    pub fn evaluated(&self, from: usize, max: usize) -> Result<Evaluated> {
        let state = self.parts().eval.lock();
        let Some(last) = &state.last else {
            fail!(
                NotFound,
                "there is no answer of a script to read on in: give browser_evaluate an expression"
            );
        };
        // Whole, before the cut: a password typed since then must not show in parts either.
        let text = self.scrub(&last.text);
        let (text, next) = part(&text, from, max)?;
        Ok(Evaluated {
            text,
            next,
            threw: last.threw,
        })
    }
}

/// A part of a long text, and where the rest begins.
pub(crate) fn part(text: &str, from: usize, max: usize) -> Result<(String, Option<usize>)> {
    let max = if max == 0 { PART } else { max.min(MOST) };
    let total = text.chars().count();
    if from > total {
        fail!(Argument, "offset is 0 to {total}");
    }
    let part = text.chars().skip(from).take(max).collect();
    Ok((part, Some(from + max).filter(|next| *next < total)))
}

impl Run<'_> {
    /// Runs the script on its own.
    async fn alone(&self) -> std::result::Result<String, Failed> {
        let script = self.script;
        let code = script.trim_end_matches(NO_CODE_AFTER);
        let begins = without_comments(code);
        // `{a: 1}` is an object to whoever writes it, and `function () {}` a value: to JavaScript they are
        // a block and a mistake, but in brackets they are what was meant.
        let value = code.ends_with('}')
            && ["{", "function", "async function"]
                .iter()
                .any(|front| begins.starts_with(front));
        let mut answer = match value {
            true => self.evaluate(&format!("({code}\n)")).await?,
            false => self.evaluate(script).await?,
        };
        if value && answer.is_misread() {
            answer = self.evaluate(script).await?;
        }
        if answer.is_misread() && answer.says("Illegal return") {
            let wrapped = format!("(async () => {{{script}\n}})()");
            answer = self.evaluate(&wrapped).await?;
        }
        let value = self.value(answer)?;
        let Some(id) = &value.object_id else {
            return Ok(primitive(&value));
        };
        let how = if value.r#type == "function" && is_whole(script, &value.description) {
            "call"
        } else {
            "value"
        };
        self.show(id, how).await
    }

    /// Calls the script, a function, with an element, in the world of the element's own page.
    async fn on(&self, r: &str, element: &Element) -> std::result::Result<String, Failed> {
        #[derive(Deserialize)]
        struct Resolved {
            object: Remote,
        }
        // Without a context this is the object of the page's own world.
        let resolved: Resolved = self
            .call(
                "DOM.resolveNode",
                json!({"backendNodeId": element.node, "objectGroup": self.world.group(&self.session)}),
            )
            .await
            .map_err(|failed| match failed {
                Failed::Error(e) => Failed::Error(gone(r, element, e)),
                other => other,
            })?;
        let Some(id) = resolved.object.object_id else {
            return Ok("null".into());
        };
        let answer: Answer = self
            .call(
                "Runtime.callFunctionOn",
                json!({
                    "objectId": id,
                    "functionDeclaration": self.script.trim_end_matches(NO_CODE_AFTER),
                    "arguments": [{"objectId": id}],
                    "objectGroup": self.world.group(&self.session),
                    "userGesture": true,
                }),
            )
            .await?;
        let value = self.value(answer)?;
        match &value.object_id {
            Some(id) => self.show(id, "value").await,
            None => Ok(primitive(&value)),
        }
    }

    async fn evaluate(&self, script: &str) -> std::result::Result<Answer, Failed> {
        let left = self.end.saturating_duration_since(Instant::now());
        self.call(
            "Runtime.evaluate",
            json!({
                "expression": script,
                "objectGroup": self.world.group(&self.session),
                // With `await` at the top, and with a name that may be declared again.
                "replMode": true,
                "awaitPromise": true,
                "userGesture": true,
                "timeout": left.as_millis().max(1) as u64,
            }),
        )
        .await
    }

    /// What a value is, as text; a promise is waited for.
    async fn show(&self, id: &str, how: &str) -> std::result::Result<String, Failed> {
        let answer: Answer = self
            .call(
                "Runtime.callFunctionOn",
                json!({
                    "objectId": id,
                    "functionDeclaration": SHOW,
                    "arguments": [{"value": how}, {"value": KEEP}],
                    "objectGroup": self.world.group(&self.session),
                    "returnByValue": true,
                    "awaitPromise": true,
                    "userGesture": true,
                }),
            )
            .await?;
        let value = self.value(answer)?.value.unwrap_or_default();
        let shown: Shown = serde_json::from_value(value)
            .map_err(|_| Error::new(Kind::Browser, "the script's value could not be read"))?;
        Ok(cut(shown.text, shown.length))
    }

    async fn call<R: serde::de::DeserializeOwned>(
        &self,
        method: &str,
        params: Value,
    ) -> std::result::Result<R, Failed> {
        // Chrome ends a loop itself at the script's time, and says so a moment later.
        let late = self.end + Duration::from_millis(250);
        let left = late.saturating_duration_since(Instant::now());
        let answer = self.session.call_within(left + 2 * PROBE, method, params);
        tokio::pin!(answer);
        if let Ok(answer) = tokio::time::timeout_at(late, &mut answer).await {
            return answer.map_err(|e| self.failed(&e));
        }
        let probe = self.session.call_within::<Value>(
            PROBE,
            "Runtime.evaluate",
            json!({"expression": "1"}),
        );
        // Chrome answers in order: when it did stop the script, that comes before the probe's answer.
        tokio::select! {
            biased;
            answer = &mut answer => answer.map_err(|e| self.failed(&e)),
            idle = probe => Err(match idle {
                Ok(_) => Failed::Waits,
                Err(_) => Failed::Runs,
            }),
        }
    }

    fn failed(&self, e: &cdp::Error) -> Failed {
        let error = |kind, text: &str| Failed::Error(Error::new(kind, text));
        if matches!(e, cdp::Error::NoAnswer { .. }) {
            return Failed::Runs;
        }
        if e.says("Execution was terminated")
            || (e.says("Internal error") && Instant::now() >= self.end)
        {
            return Failed::Stopped;
        }
        if e.is_lost() || matches!(e, cdp::Error::Closed) {
            return error(Kind::Ended, "the tab ended while the script ran");
        }
        if e.says("does not evaluate to a function") {
            return Failed::Threw(WITH_REF.into());
        }
        if [
            "navigated",
            "Cannot find context",
            "context was destroyed",
            "find object with id",
        ]
        .iter()
        .any(|words| e.says(words))
        {
            return error(
                Kind::Script,
                "the page went to another document while the script ran, so its answer is lost: look with browser_snapshot",
            );
        }
        if matches!(e, cdp::Error::Shape { .. }) {
            return error(
                Kind::Script,
                "the script's value holds half a character and cannot be shown: answer with JSON.stringify of it",
            );
        }
        // Not Chrome's own words: they may quote the script or the page.
        error(Kind::Browser, "the script could not be run")
    }

    fn value(&self, answer: Answer) -> std::result::Result<Remote, Failed> {
        match answer.exception_details {
            Some(thrown) => Err(Failed::Threw(self.threw(&thrown))),
            None => Ok(answer.result),
        }
    }

    /// What a script threw, in one line: name, message, and the line of the script it came from.
    fn threw(&self, thrown: &Thrown) -> String {
        let book = self.page.book();
        let (message, places) = thrown.read();
        let mut text = format!("threw: {}", remote::line(&book, &message, 500));
        let lines: Vec<&str> = self.script.lines().collect();
        let ours = match places.iter().find(|p| p.address == ANONYMOUS) {
            Some(place) => Some(place.line),
            // One that could not be read never ran, and has no stack.
            None if places.is_empty() && thrown.script_id.is_some() => Some(thrown.line_number + 1),
            None => None,
        };
        let mut at = vec![];
        if let Some(place) = places.first().filter(|p| p.address != ANONYMOUS) {
            at.push(format!("in {}", book.scrub_cut(&place.line_text())));
        }
        if let Some(line) = ours {
            let line = line.clamp(1, lines.len().max(1));
            let mut said = format!("line {line}");
            if lines.len() > 1 {
                let source = clean(&book.scrub(lines[line - 1]), 100);
                said.push_str(&format!(": {source}"));
            }
            at.push(said);
        }
        if !at.is_empty() {
            text.push_str(&format!(" ({})", at.join(", called from ")));
        }
        text
    }

    /// Ends what still runs, and says what happened.
    async fn stop(&self) -> Error {
        let ended = self
            .session
            .call_within::<Value>(Duration::from_secs(2), "Runtime.terminateExecution", ())
            .await;
        match ended {
            Ok(_) => self.stopped(),
            Err(_) => self.late(
                "still ran after",
                "the page does not answer: load it again with browser_navigate",
            ),
        }
    }

    fn stopped(&self) -> Error {
        self.late("still ran after", "it was stopped, and the page works on")
    }

    fn late(&self, what: &str, then: &str) -> Error {
        let seconds = self.limit.as_secs_f64();
        Error::new(
            Kind::TimedOut,
            format!("the script {what} {seconds} s: {then}"),
        )
    }
}

impl Answer {
    /// The script could not be read, so nothing of it ran.
    fn is_misread(&self) -> bool {
        self.exception_details.as_ref().is_some_and(|thrown| {
            let error = thrown.exception.as_ref();
            error.is_some_and(|e| {
                e.class_name == "SyntaxError" && !e.description.contains("\n    at ")
            })
        })
    }

    fn says(&self, text: &str) -> bool {
        let error = self
            .exception_details
            .as_ref()
            .and_then(|t| t.exception.as_ref());
        error.is_some_and(|e| e.description.contains(text))
    }
}

fn primitive(value: &Remote) -> String {
    match &value.value {
        Some(value) => {
            let text = value.to_string();
            let length = text.chars().count();
            cut(text.chars().take(KEEP).collect(), length)
        }
        None if value.subtype == "null" => "null".into(),
        None => value.text(),
    }
}

fn cut(text: String, length: usize) -> String {
    if length <= KEEP {
        return text;
    }
    format!("{text}… (cut here: {length} characters in all)")
}

#[cfg(test)]
mod tests;
