//! What the window is shown of the open browsers (`docs/view.md`).

use std::time::Duration;

use serde::Serialize;
use store::{Project, State as Rest};
use tokio::sync::broadcast;

use crate::session::Session;
use crate::{Host, Result, stored};

#[derive(Clone, Debug)]
pub enum Event {
    Project(Project),
    /// Opened or changed.
    Browser(Box<Seen>),
    /// Closed or asleep.
    Gone(String),
    /// Where the call that runs is about to act, in CSS pixels of the page.
    Pointer {
        id: String,
        x: f64,
        y: f64,
        area: Option<[f64; 4]>,
        tool: String,
    },
}

/// An open browser.
#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Seen {
    pub id: String,
    pub project: Option<String>,
    pub agent: String,
    pub client: String,
    pub opened: i64,
    pub used: i64,
    /// How much it was used until then, for the window to give it a size.
    #[serde(rename = "use")]
    pub uses: f64,
    pub starting: bool,
    #[serde(flatten)]
    pub shown: Shown,
    pub profile: Option<String>,
    pub doing: Option<Doing>,
    pub last: Option<LastStep>,
}

/// The page a session shows.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct Shown {
    pub title: String,
    pub url: String,
    pub width: u32,
    pub height: u32,
    pub device: Option<String>,
    pub tabs: usize,
}

/// The call that runs.
#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Doing {
    pub tool: String,
    pub text: String,
    pub since: i64,
}

/// The call that ended last.
#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct LastStep {
    pub n: u32,
    pub at: i64,
    pub took: i64,
    pub tool: String,
    pub text: String,
    pub url: String,
    pub error: Option<String>,
    #[serde(rename = "box")]
    pub area: Option<[f64; 4]>,
    pub width: u32,
    pub height: u32,
    pub before: Option<String>,
    pub after: Option<String>,
}

impl Session {
    /// `None` for one that has no browser.
    pub(crate) fn seen(&self) -> Option<Seen> {
        let state = self.state();
        let row = &state.row;
        matches!(row.state, Rest::Starting | Rest::Live).then(|| Seen {
            id: self.id.clone(),
            project: row.holder.project.clone(),
            agent: row.holder.agent.clone(),
            client: row.holder.label.clone(),
            opened: row.created,
            used: row.used,
            uses: state.uses.0,
            starting: row.state == Rest::Starting,
            shown: state.shown.clone(),
            profile: state.profile.clone(),
            doing: state.doing.clone(),
            last: state.last.clone(),
        })
    }
}

impl Host {
    /// The open browsers and their projects, and every change from here on.
    pub fn look(&self) -> Result<(Vec<Project>, Vec<Seen>, broadcast::Receiver<Event>)> {
        // First the listening: what changes meanwhile is told twice, not lost.
        let events = self.0.events.subscribe();
        let sessions: Vec<_> = self.0.sessions.lock().values().cloned().collect();
        let mut open: Vec<Seen> = sessions.iter().filter_map(|s| s.seen()).collect();
        open.sort_by(|a, b| (a.opened, &a.id).cmp(&(b.opened, &b.id)));
        let projects = self.0.store.projects().map_err(stored)?;
        let projects = projects.into_iter().map(|p| p.project).collect();
        Ok((projects, open, events))
    }

    /// The live picture of an open browser, at most `width` pixels wide, with a pause between two frames.
    pub fn cast(&self, id: &str, width: u32, pause: Duration) -> Option<page::Cast> {
        let session = self.0.sessions.lock().get(id).cloned()?;
        let runtime = session.runtime().filter(|r| r.lost().is_none())?;
        Some(runtime.tabs.cast_slowly(width, pause))
    }

    /// Tells the window how a session looks now.
    pub(crate) fn told(&self, session: &Session) {
        if let Some(seen) = session.seen() {
            self.event(Event::Browser(Box::new(seen)));
        }
    }
}
