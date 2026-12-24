//! A call's turn in a browser: from here until it is dropped no other call reaches the session.

use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;

use page::{Error, Kind, Page, Tabs};
use store::{Done, NewStep};
use tokio::sync::{OwnedMutexGuard, watch};
use tokio::time::Instant;

use crate::make::Picked;
use crate::runtime::Runtime;
use crate::seen::{Doing, LastStep};
use crate::session::Session;
use crate::{Caller, Host, Open, Result, START, stored};

/// How long after a call the page is looked at again: a click may load another one.
const LATER: Duration = Duration::from_millis(1200);

pub struct Turn {
    host: Host,
    session: Arc<Session>,
    runtime: Arc<Runtime>,
    stop: watch::Receiver<Option<String>>,
    /// What the agent has to know first: that the browser is new, woke, or had to be replaced.
    pub notes: Vec<String>,
    began: i64,
    /// Last: the next call may come when the rest is done.
    _turn: OwnedMutexGuard<()>,
}

/// What a call leaves behind.
#[derive(Debug, Default)]
pub struct Outcome {
    /// Address and title of the page after it.
    pub page: Option<(String, String)>,
    /// Its line in the History, if it gets one.
    pub step: Option<NewStep>,
}

impl Host {
    /// The turn of a call that names a session, or means its caller's own. Without one, `make` opens one.
    pub async fn turn(&self, caller: &Caller, session: Option<&str>, make: bool) -> Result<Turn> {
        let mut notes = Vec::new();
        let session = match session {
            Some(id) => self.named(caller, id)?,
            None => self.own(caller, make, &mut notes).await?,
        };
        self.enter(caller, session.into(), notes).await
    }

    /// Waits for the session's turn and gives it a browser. What it starts goes on when the caller hangs up.
    pub(crate) async fn enter(
        &self,
        caller: &Caller,
        picked: Picked,
        notes: Vec<String>,
    ) -> Result<Turn> {
        let (host, caller) = (self.clone(), caller.clone());
        let entering = tokio::spawn(async move {
            let Picked { session, made } = picked;
            let until = Instant::now() + START;
            let mut notes = notes;
            let turn = session.turn(until).await?;
            if session.is_closed() {
                return Err(session.over());
            }
            let stop = session.stops();
            if let Some(why) = stop.borrow().clone() {
                return Err(Error::new(Kind::Ended, why));
            }
            // With each turn: a call may name a session without taking it over.
            host.let_read(&session, &caller);
            let runtime = match host.carry(&session, &stop, until, &mut notes).await {
                Ok(runtime) => runtime,
                Err(e) => {
                    // Put to sleep by another call, or by the end of the daemon, it did not fail.
                    let failed = !host.is_ending() && !stop.has_changed().unwrap_or(true);
                    if let Some(made) = made.filter(|_| failed) {
                        host.unmake(&session, made).await;
                    }
                    return Err(e);
                }
            };
            Ok(Turn {
                host,
                session,
                runtime,
                stop,
                notes,
                began: store::now(),
                _turn: turn,
            })
        });
        match entering.await {
            Ok(turn) => turn,
            Err(e) => Err(Error::new(
                Kind::Browser,
                format!("The daemon failed ({e}). Call again."),
            )),
        }
    }
}

impl Turn {
    /// The session's id.
    pub fn id(&self) -> &str {
        &self.session.id
    }

    /// The folder for the session's own files, which goes with it.
    pub fn folder(&self) -> PathBuf {
        self.host.folder(&self.session.id)
    }

    /// The tab that is selected.
    pub fn page(&self) -> Page {
        self.runtime.tabs.selected()
    }

    pub fn tabs(&self) -> &Tabs {
        &self.runtime.tabs
    }

    /// The name of its profile.
    pub fn profile(&self) -> Option<String> {
        self.session.state().profile.clone()
    }

    pub fn host(&self) -> &Host {
        &self.host
    }

    /// Keeps the look of its pages for when it wakes: size, motion, lightness.
    pub fn keep(&self, open: &Open) -> Result<()> {
        self.host.keep_look(&self.session, open)
    }

    /// Why no page of it may open an address.
    pub fn refused(&self, url: &str) -> Option<String> {
        self.runtime.chrome.guard.refused(&self.page(), url)
    }

    /// Says what the call does, for the window.
    pub fn doing(&self, tool: &str, text: &str) {
        self.runtime.aimed.lock().take();
        self.session.state().doing = Some(Doing {
            tool: tool.to_string(),
            text: text.to_string(),
            since: self.began,
        });
        self.host.told(&self.session);
    }

    /// Returns when the call cannot go on: its browser is gone or hangs, or the session was closed. Run the
    /// call beside it.
    pub async fn ended(&self) -> Error {
        let mut stop = self.stop.clone();
        let stopped = async {
            let why = stop.wait_for(Option::is_some).await;
            why.ok().and_then(|why| why.clone())
        };
        let why = tokio::select! {
            Some(why) = stopped => why,
            why = self.runtime.when_lost() => why,
            why = self.runtime.when_hung(self.host.0.times.patience) => why,
        };
        Error::new(Kind::Ended, why)
    }

    /// Whether its browser is gone. Another turn gets a new one, on the same pages.
    pub fn is_lost(&self) -> bool {
        self.runtime.lost().is_some()
    }

    /// Where its last action landed, in CSS pixels of the page.
    pub fn aimed(&self) -> Option<[f64; 4]> {
        *self.runtime.aimed.lock()
    }

    /// The browser that carries it now; another one has another number.
    pub fn browser(&self) -> u64 {
        self.runtime.number
    }

    /// Writes a step into the History, and answers with its number.
    pub fn step(&self, outcome: Outcome) -> u32 {
        let now = store::now();
        let done = Done {
            session: self.session.id.clone(),
            at: now,
            page: outcome.page.clone(),
            step: outcome.step.clone(),
        };
        let n = match self.host.0.store.call_done(done).map_err(stored) {
            Ok(n) => n,
            Err(e) => {
                tracing::warn!("a call was not written down: {e}");
                0
            }
        };
        let mut state = self.session.state();
        if let Some((url, title)) = outcome.page {
            state.shown.url = url;
            state.shown.title = title;
        }
        if let Some(step) = outcome.step {
            state.last = Some(LastStep {
                n,
                at: step.at,
                took: step.took,
                tool: step.tool,
                text: step.text,
                url: step.url,
                error: step.error,
                area: step.area,
                width: step.width,
                height: step.height,
                before: step.before,
                after: step.after,
            });
        }
        n
    }
}

impl Drop for Turn {
    fn drop(&mut self) {
        let used = store::now();
        {
            let mut state = self.session.state();
            state.doing = None;
            state.row.used = used;
            state.uses.one_more(used);
        }
        self.host.told(&self.session);
        let (host, session, runtime) = (
            self.host.clone(),
            self.session.clone(),
            self.runtime.clone(),
        );
        // The daemon may be on its way out.
        let Ok(spawner) = tokio::runtime::Handle::try_current() else {
            return;
        };
        spawner.spawn(async move {
            tokio::time::sleep(LATER).await;
            // Calls that follow closely are looked after once, by the last, or now and then in between.
            let state = |s: &Session| {
                let state = s.state();
                let spared = state.spare.as_ref().map_or(0, |(_, at)| *at);
                (state.row.used, spared)
            };
            let (last, spared) = state(&session);
            if last == used || spared + 15_000 < store::now() {
                host.spare(&session, &runtime).await;
            }
            if last == used {
                runtime.free().await;
            }
        });
    }
}
