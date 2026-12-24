use std::sync::Arc;
use std::time::Duration;

use page::{Error, Folders, Kind, Viewport};
use parking_lot::{Mutex, MutexGuard};
use serde::{Deserialize, Serialize};
use store::{Kept, Project, State as Rest};
use tokio::sync::{OwnedMutexGuard, watch};
use tokio::time::{Instant, timeout_at};

use crate::runtime::Runtime;
use crate::seen::{Doing, LastStep, Shown};
use crate::{Event, Host, Result, stored};

/// A session that is not closed, as this daemon has it.
pub(crate) struct Session {
    pub(crate) id: String,
    /// One call at a time, in the order they came.
    turn: Arc<tokio::sync::Mutex<()>>,
    /// How long one waits for it.
    waits: Duration,
    /// Why no call may go on in it: it is being closed.
    stop: watch::Sender<Option<String>>,
    /// Held while its browser is read for what must be kept.
    pub(crate) sparing: tokio::sync::Mutex<()>,
    state: Mutex<State>,
}

/// Why a session sleeps that was in use until the daemon ended.
pub(crate) const DAEMON_ENDED: &str = "the daemon ended";

pub(crate) struct State {
    pub(crate) row: store::Session,
    /// Its profile's name.
    pub(crate) profile: Option<String>,
    /// Where its holder works.
    pub(crate) project: Option<Project>,
    /// What its pages may open: of the call that has its turn, or had it last.
    pub(crate) folders: Folders,
    pub(crate) runtime: Option<Arc<Runtime>>,
    pub(crate) shown: Shown,
    pub(crate) doing: Option<Doing>,
    pub(crate) last: Option<LastStep>,
    pub(crate) uses: Uses,
    /// What a crash would lose otherwise, and when it was read.
    pub(crate) spare: Option<(Kept, i64)>,
    /// The daemon before this one was ended by force, and its browser with it.
    pub(crate) cut: bool,
    /// When its browsers broke, within the last minutes.
    pub(crate) broke: Vec<Instant>,
}

/// Its calls, each half as much after ten minutes, and when that was counted.
#[derive(Clone, Copy, Debug, Default)]
pub(crate) struct Uses(pub(crate) f64, i64);

impl Uses {
    pub(crate) fn one_more(&mut self, now: i64) {
        const HALF: f64 = 600_000.0;
        let since = now.saturating_sub(self.1).max(0) as f64;
        *self = Uses(self.0 * (-since / HALF).exp2() + 1.0, now);
    }
}

/// The size of a session's page, as it is kept with the session.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub(crate) struct KeptSize {
    #[serde(flatten)]
    pub(crate) view: Viewport,
    /// The device it is, "" for none.
    #[serde(default)]
    pub(crate) name: String,
}

impl Session {
    pub(crate) fn new(
        row: store::Session,
        profile: Option<String>,
        project: Option<Project>,
        waits: Duration,
    ) -> Arc<Session> {
        let size: KeptSize = serde_json::from_str(&row.viewport).unwrap_or_default();
        Arc::new(Session {
            id: row.id.clone(),
            turn: Arc::default(),
            waits,
            stop: watch::Sender::new(None),
            sparing: tokio::sync::Mutex::default(),
            state: Mutex::new(State {
                shown: Shown {
                    url: row.url.clone(),
                    title: row.title.clone(),
                    width: size.view.width,
                    height: size.view.height,
                    device: (!size.name.is_empty()).then_some(size.name),
                    tabs: 1,
                },
                row,
                profile,
                project,
                folders: Folders::default(),
                runtime: None,
                doing: None,
                last: None,
                uses: Uses::default(),
                spare: None,
                cut: false,
                broke: Vec::new(),
            }),
        })
    }

    pub(crate) fn state(&self) -> MutexGuard<'_, State> {
        self.state.lock()
    }

    pub(crate) fn runtime(&self) -> Option<Arc<Runtime>> {
        self.state.lock().runtime.clone()
    }

    pub(crate) fn is_on(&self, runtime: &Runtime) -> bool {
        let now = self.runtime();
        now.is_some_and(|now| std::ptr::eq(&*now, runtime))
    }

    /// Takes a browser that was started for it; false when it was closed or put to sleep meanwhile.
    pub(crate) fn takes(
        &self,
        runtime: &Arc<Runtime>,
        stop: &watch::Receiver<Option<String>>,
    ) -> bool {
        // A close stops first and then takes the browser, under this lock too: one of both sees the other.
        let mut state = self.state.lock();
        let goes_on = state.row.state != Rest::Closed && !stop.has_changed().unwrap_or(true);
        if goes_on {
            state.runtime = Some(runtime.clone());
        }
        goes_on
    }

    pub(crate) fn is_closed(&self) -> bool {
        self.state.lock().row.state == Rest::Closed
    }

    /// The session's turn, if no call has it.
    pub(crate) fn try_turn(&self) -> Option<OwnedMutexGuard<()>> {
        self.turn.clone().try_lock_owned().ok()
    }

    /// Waits for the calls before this one.
    pub(crate) async fn turn(&self, until: Instant) -> Result<OwnedMutexGuard<()>> {
        let until = until.min(Instant::now() + self.waits);
        match timeout_at(until, self.turn.clone().lock_owned()).await {
            Ok(turn) => Ok(turn),
            Err(_) => {
                let state = self.state();
                let doing = match &state.doing {
                    Some(doing) => format!("{} still runs in it ({})", doing.tool, doing.text),
                    None => "another call still has it".to_string(),
                };
                Err(Error::new(
                    Kind::Busy,
                    format!(
                        "Browser {} is busy: {doing}. Wait for that call's answer, or work in one of your own: \
                         browser_open {{\"new\": true}} and pass its id as `session`.",
                        self.id
                    ),
                ))
            }
        }
    }

    /// Ends the call that runs, and those that wait for it, until [`resume`](Session::resume).
    pub(crate) fn stop(&self, why: &str) {
        self.stop.send_replace(Some(why.to_string()));
    }

    pub(crate) fn resume(&self) {
        self.stop.send_replace(None);
    }

    /// Told when a call has to end.
    pub(crate) fn stops(&self) -> watch::Receiver<Option<String>> {
        self.stop.subscribe()
    }

    /// The error of a session that is over.
    pub(crate) fn over(&self) -> Error {
        let state = self.state();
        let why = match state.row.why.as_str() {
            "" => String::new(),
            why => format!(" ({why})"),
        };
        Error::new(
            Kind::Ended,
            format!(
                "Browser {} was closed{why}. browser_navigate without `session` opens a new one.",
                self.id
            ),
        )
    }
}

impl Host {
    /// Writes what a session is now, and tells the window.
    pub(crate) fn set_rest(&self, session: &Session, rest: Rest, why: &str) -> Result<()> {
        // A closed session stays closed, whoever comes late.
        let late = || rest != Rest::Closed && session.is_closed();
        if let Err(e) = self.0.store.set_state(&session.id, rest, why) {
            return Err(if late() { session.over() } else { stored(e) });
        }
        if late() {
            return Err(session.over());
        }
        {
            let mut state = session.state();
            state.row.state = rest;
            state.row.why = why.to_string();
            if rest == Rest::Closed {
                state.row.current = false;
            }
        }
        match rest {
            Rest::Starting | Rest::Live => self.told(session),
            Rest::Asleep | Rest::Closed => self.event(Event::Gone(session.id.clone())),
        }
        Ok(())
    }

    /// The sessions of a daemon before this one: their browsers are gone, they are not.
    pub(crate) fn take_over(&self) -> Result<()> {
        let store = &self.0.store;
        let mut sessions = self.0.sessions.lock();
        for mut row in store.open_sessions().map_err(stored)? {
            let cut = row.state != Rest::Asleep;
            if cut {
                store
                    .set_state(&row.id, Rest::Asleep, DAEMON_ENDED)
                    .map_err(stored)?;
                row.state = Rest::Asleep;
                row.why = DAEMON_ENDED.to_string();
            }
            let profile = match &row.profile {
                Some(id) => store.profile(id).map_err(stored)?.map(|p| p.name),
                None => None,
            };
            let project = match &row.holder.project {
                Some(id) => store.project(id).map_err(stored)?,
                None => None,
            };
            let waits = self.0.times.turn;
            let session = Session::new(row, profile, project, waits);
            session.state().cut = cut;
            sessions.insert(session.id.clone(), session);
        }
        Ok(())
    }
}
