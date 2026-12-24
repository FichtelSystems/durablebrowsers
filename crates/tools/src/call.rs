//! A call that works on a page: its turn in the browser, what it says, and what helps when it fails.

use std::time::Duration;

use host::{Caller, Open, Outcome, Turn};
use page::{Error, Kind, Mode, Page, SnapshotOptions, clean};
use serde_json::Value;
use store::NewStep;
use tokio::time::Instant;

use crate::tool::{Run, Tool};
use crate::words::words;
use crate::{Answer, Result, Tools};

const TITLE: usize = 120;

/// Characters of the page a failed call shows, so that the next one can be right.
const SHOWN: usize = 4000;

/// The page a tool works on.
pub(crate) struct On<'a> {
    pub(crate) tools: &'a Tools,
    pub(crate) caller: &'a Caller,
    pub(crate) turn: &'a Turn,
    /// The tab that is selected.
    pub(crate) page: Page,
    /// It is a step of a batch, which says at its end what changed.
    pub(crate) step: bool,
}

/// What a tool says when it did what was asked.
#[derive(Debug, Default)]
pub(crate) struct Said {
    /// A few words for the first line: `clicked button "Save"`.
    pub(crate) note: String,
    pub(crate) body: String,
    pub(crate) pictures: Vec<Vec<u8>>,
    /// It answers, but what was asked did not happen: a batch that stopped.
    pub(crate) failed: bool,
}

impl Said {
    pub(crate) fn note(note: impl Into<String>) -> Said {
        Said {
            note: note.into(),
            ..Said::default()
        }
    }

    pub(crate) fn body(body: impl Into<String>) -> Said {
        Said {
            body: body.into(),
            ..Said::default()
        }
    }
}

impl On<'_> {
    /// What an action says: what it did, and what changed on the page.
    pub(crate) async fn acted(&self, note: String, navigated: bool) -> Result<Said> {
        let mut said = Said::note(if navigated {
            format!("{note} (navigated)")
        } else {
            note
        });
        if !self.step {
            // The action may have opened or closed a tab.
            let changed = self.turn.page().changes().await?.text;
            said.body = self.with_new_tabs(changed).await;
        }
        Ok(said)
    }

    /// Says of a tab that just opened what it shows, and how to get there: its line is written before
    /// anything has loaded.
    async fn with_new_tabs(&self, text: String) -> String {
        const OPENED: &str = "a new tab opened: ";
        let mut out = Vec::new();
        for line in text.lines() {
            let id = line.strip_prefix(OPENED).and_then(|l| l.split(' ').next());
            let shown = match id {
                Some(id) => self.new_tab(id).await,
                None => None,
            };
            out.push(shown.map_or_else(|| line.to_string(), |shown| format!("{OPENED}{shown}")));
        }
        out.join("\n") + if text.ends_with('\n') { "\n" } else { "" }
    }

    async fn new_tab(&self, id: &str) -> Option<String> {
        let until = Instant::now() + NEW_TAB;
        loop {
            let all = self.turn.tabs().list().await;
            let tab = all.into_iter().find(|tab| tab.id == id && !tab.selected)?;
            if tab.title.is_empty() && Instant::now() < until {
                tokio::time::sleep(Duration::from_millis(50)).await;
                continue;
            }
            let title = match clean(&tab.title, 80) {
                title if title.is_empty() => title,
                title => format!(" \"{title}\""),
            };
            return Some(format!(
                "{id}{title} {}: browser_tabs {{\"action\": \"select\", \"tab\": \"{id}\"}} shows it",
                clean(&tab.url, 200)
            ));
        }
    }
}

/// How long a tab that opened may take to say what it shows.
const NEW_TAB: Duration = Duration::from_secs(1);

/// Runs a tool on the caller's page.
pub(crate) async fn on_page(
    tools: &Tools,
    caller: &Caller,
    tool: &'static Tool,
    mut args: Value,
) -> Answer {
    let session = args
        .as_object_mut()
        .and_then(|args| args.remove("session"))
        .and_then(|s| s.as_str().map(str::to_string));
    let mut broke = false;
    let mut ended = tools.0.watches.make_way(caller, session.as_deref());
    loop {
        let turn = tools
            .host()
            .turn(caller, session.as_deref(), tool.opens)
            .await;
        let turn = match turn {
            Ok(mut turn) => {
                turn.notes.extend(ended.take());
                turn
            }
            Err(e) => return Answer::error(e.text),
        };
        match in_turn(tools, caller, tool, args.clone(), turn).await {
            Done::Answered(answer) => return answer,
            // Nothing was changed, so it can be done again: the next turn has another browser.
            Done::Broke(e) if (tool.reads || did_nothing(&e)) && !broke => broke = true,
            Done::Broke(error) => return after_a_break(tools, caller, session, error).await,
        }
    }
}

/// Opens a browser as asked, and does in it what the tool does.
pub(crate) async fn opened(
    tools: &Tools,
    caller: &Caller,
    tool: &'static Tool,
    open: Open,
    args: Value,
) -> Result<Answer> {
    let turn = tools.host().open(caller, open).await?;
    match in_turn(tools, caller, tool, args, turn).await {
        Done::Answered(answer) => Ok(answer),
        Done::Broke(error) => Err(error),
    }
}

/// It was refused before it touched the page.
pub(crate) fn did_nothing(error: &Error) -> bool {
    matches!(
        error.kind,
        Kind::Argument | Kind::StaleRef | Kind::NotFound | Kind::Hidden | Kind::Disabled
    )
}

enum Done {
    Answered(Answer),
    /// The browser went away under it.
    Broke(Error),
}

async fn in_turn(
    tools: &Tools,
    caller: &Caller,
    tool: &'static Tool,
    args: Value,
    mut turn: Turn,
) -> Done {
    let notes = std::mem::take(&mut turn.notes);
    let on = On {
        tools,
        caller,
        turn: &turn,
        page: turn.page(),
        step: false,
    };
    let result = stepped(&on, tool, args).await;
    if turn.is_lost()
        && let Err(error) = result
    {
        return Done::Broke(error);
    }
    let page = turn.page();
    Done::Answered(match result {
        Ok(said) => {
            let mut out = head(&turn, &page, said.note, notes).await;
            if let Some(dialog) = page.dialog() {
                out += &format!("{}\n", dialog.line());
            }
            out += &said.body;
            Answer {
                text: page.scrub(&out),
                pictures: said.pictures,
                failed: said.failed,
            }
        }
        Err(error) => {
            let mut out = format!("{} · {}\n", turn.id(), error.text);
            for note in notes {
                out += &format!("({note})\n");
            }
            // Refs of a page that is gone help nobody; those of the page that is there do.
            if error.kind == Kind::StaleRef && page.dialog().is_none() {
                out += &shown_now(&page).await;
            }
            Answer::error(page.scrub(&out))
        }
    })
}

/// Runs a tool and writes it into the History.
pub(crate) async fn stepped(on: &On<'_>, tool: &'static Tool, args: Value) -> Result<Said> {
    // The steps of a batch are written one by one.
    if tool.name == "browser_batch" {
        return within(on, tool, args).await;
    }
    let began = store::now();
    let text = on.page.scrub(&words(tool.name, &args, Some(&on.page)));
    on.turn.doing(tool.name, &text);
    let records = &on.tools.0.records;
    let record = records.begin(on.turn, tool.reads);
    let result = within(on, tool, args).await;

    let page = on.turn.page();
    let shown = if on.turn.is_lost() {
        None
    } else {
        page.info().await.ok()
    };
    let view = page.viewport();
    let error = result.as_ref().err();
    let step = NewStep {
        at: began,
        took: store::now() - began,
        tool: tool.name.to_string(),
        text,
        url: shown.clone().unwrap_or_default().0,
        error: error.map(|e| clean(&page.scrub(&e.text), 2000)),
        kind: error.map_or(String::new(), |e| e.kind.as_str().to_string()),
        area: on.turn.aimed(),
        width: view.width,
        height: view.height,
        before: record.before.clone(),
        after: None,
    };
    let n = on.turn.step(Outcome {
        page: shown,
        step: Some(step),
    });
    records.end(on.turn.id(), n, record);
    result
}

/// The tool's own code, until its browser goes away or somebody closes the session.
async fn within(on: &On<'_>, tool: &'static Tool, args: Value) -> Result<Said> {
    tokio::select! {
        result = run(on, tool, args) => result,
        error = on.turn.ended() => Err(error),
    }
}

/// Runs the code, and makes of a dialog or a tab that closed under it what it is: no failure.
async fn run(on: &On<'_>, tool: &'static Tool, args: Value) -> Result<Said> {
    let Run::Page(run) = tool.run else {
        return Err(Error::new(
            Kind::Argument,
            format!("{} is no step on a page.", tool.name),
        ));
    };
    if !tool.under_dialog
        && let Some(dialog) = on.page.dialog()
    {
        return Err(Error::new(Kind::Dialog, dialog.line()));
    }
    match run(on, args).await {
        Err(error) if !tool.under_dialog && error.kind != Kind::Argument => {
            if on.page.dialog().is_some() {
                return Ok(Said::note("a dialog opened"));
            }
            if on.page.is_gone() && !on.turn.is_lost() {
                return Ok(Said::note(format!("tab {} closed", on.page.tab())));
            }
            Err(error)
        }
        result => result,
    }
}

/// The first line of an answer: which browser, where it is, and what is worth knowing.
pub(crate) async fn head(turn: &Turn, page: &Page, note: String, notes: Vec<String>) -> String {
    let (url, title) = page.info().await.unwrap_or_default();
    let mut parts = vec![turn.id().to_string(), clean(&title, TITLE), url, note];
    parts.extend(notes);
    let open = turn.tabs().count();
    if open > 1 {
        parts.push(format!("tab {} ({open} open)", page.tab()));
    }
    parts.extend(page.take_notices());
    parts.retain(|p| !p.is_empty());
    parts.join(" · ") + "\n"
}

/// What can be operated on the page now, for an answer that has to help.
async fn shown_now(page: &Page) -> String {
    let o = SnapshotOptions {
        mode: Mode::Interactive,
        max_chars: SHOWN,
        ..SnapshotOptions::default()
    };
    match page.snapshot(&o).await {
        Ok(now) => format!("The page now:\n{}", now.text),
        Err(_) => String::new(),
    }
}

/// An action whose browser broke may or may not have been done: the agent gets the page as it came back.
async fn after_a_break(
    tools: &Tools,
    caller: &Caller,
    session: Option<String>,
    error: Error,
) -> Answer {
    let turn = match tools.host().turn(caller, session.as_deref(), false).await {
        Ok(turn) => turn,
        Err(again) => return Answer::error(format!("{}. {}", error.text, again.text)),
    };
    let page = turn.page();
    let (url, _) = page.info().await.unwrap_or_default();
    let now = shown_now(&page).await;
    Answer::error(page.scrub(&format!(
        "{} · {} while this ran, so it may or may not have been done. It runs again, on {url}, with its logins: \
         look before you do it again.\n{now}",
        turn.id(),
        error.text.trim_end_matches('.'),
    )))
}
