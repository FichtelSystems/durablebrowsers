//! The browsers that run: one for each profile in use, and shared ones, in which a session without a profile
//! has a context of its own.

use std::path::Path;
use std::sync::Arc;
use std::time::Duration;

use page::{Error, Guard, Kind, Rules};
use parking_lot::Mutex;
use serde::Deserialize;
use serde::de::IgnoredAny;
use serde_json::json;
use store::LogKind;
use tokio::time::{Instant, timeout_at};

use crate::{Host, Result};

/// Sessions in one shared browser.
const SEATS: usize = 10;

/// How long a browser may take to write its cookies and end.
pub(crate) const QUIT: Duration = Duration::from_secs(30);

/// What a healthy browser answers in a few milliseconds may take this long on a loaded computer.
const QUICK: Duration = Duration::from_secs(5);

pub(crate) struct Chrome {
    pub(crate) browser: chrome::Browser,
    pub(crate) guard: Guard,
    pub(crate) started: i64,
    shared: bool,
    seats: Mutex<Seats>,
}

struct Seats {
    taken: usize,
    /// It takes no more sessions and ends with its last.
    leaving: bool,
    /// Since when it has none.
    empty: i64,
}

#[derive(Default)]
pub(crate) struct Chromes {
    /// The shared ones that take sessions. Held while one starts: who comes then uses that one.
    shared: tokio::sync::Mutex<Vec<Arc<Chrome>>>,
}

/// What runs, for whoever wants to know or to replace the daemon.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq)]
pub struct Running {
    /// Sessions that have a browser.
    pub sessions: usize,
    pub asleep: usize,
    /// Browsers that sessions without a profile share.
    pub shared: usize,
    /// The end of the last call.
    pub used: i64,
    /// A call runs.
    pub busy: bool,
}

impl Chrome {
    pub(crate) fn conn(&self) -> &cdp::Conn {
        self.browser.conn()
    }

    /// Whether it still answers.
    pub(crate) async fn answers(&self) -> bool {
        let browser = self.conn().browser();
        let ping = browser.call_within::<IgnoredAny>(QUICK, "Browser.getVersion", ());
        ping.await.is_ok()
    }

    fn has_seat(&self) -> bool {
        let seats = self.seats.lock();
        !seats.leaving && seats.taken < SEATS && !self.conn().is_closed()
    }

    async fn new_context(&self) -> cdp::Result<String> {
        #[derive(Deserialize)]
        #[serde(rename_all = "camelCase")]
        struct Made {
            browser_context_id: String,
        }
        let made: Made = self
            .conn()
            .browser()
            .call_within(QUICK, "Target.createBrowserContext", ())
            .await?;
        Ok(made.browser_context_id)
    }

    /// Ends a session's context, and the browser when it was waiting for that.
    pub(crate) async fn leave(self: &Arc<Self>, context: &str) {
        let gone = json!({"browserContextId": context});
        let session = self.conn().browser();
        let _ = session
            .call_within::<IgnoredAny>(QUICK, "Target.disposeBrowserContext", gone)
            .await;
        if self.stand_up() {
            self.clone().end().await;
        }
    }

    /// Gives a seat back. True when it was the last and the browser is to be ended.
    fn stand_up(&self) -> bool {
        let mut seats = self.seats.lock();
        seats.taken -= 1;
        if seats.taken == 0 {
            seats.empty = store::now();
        }
        seats.taken == 0 && seats.leaving
    }

    /// Lets go of a browser that gave a new session no context: it ends with its last session, or now when it
    /// does not answer at all.
    async fn give_up(self: Arc<Self>) {
        self.retire();
        if self.stand_up() {
            self.end().await;
        } else if !self.answers().await && !self.answers().await {
            self.browser.kill();
        }
    }

    /// Takes no more sessions. True when it has none and is to be ended.
    fn retire(&self) -> bool {
        let mut seats = self.seats.lock();
        seats.leaving = true;
        seats.taken == 0
    }

    /// Ends the browser, true when it quit by itself; a shared one goes with its folder.
    pub(crate) async fn end(self: Arc<Self>) -> bool {
        let in_order = self.browser.quit(QUIT).await;
        if self.shared {
            let folder = self.browser.folder().to_path_buf();
            tokio::spawn(async move { remove(&folder).await });
        }
        in_order
    }
}

/// Removes a folder that processes on their way out may still hold.
pub(crate) async fn remove(folder: &Path) {
    for wait in [0, 200, 1000, 5000, 20_000] {
        tokio::time::sleep(Duration::from_millis(wait)).await;
        let folder = folder.to_path_buf();
        let removed = tokio::task::spawn_blocking(move || match std::fs::remove_dir_all(&folder) {
            Err(e) if e.kind() != std::io::ErrorKind::NotFound => Err(e),
            _ => Ok(()),
        });
        if matches!(removed.await, Ok(Ok(()))) {
            return;
        }
    }
    tracing::warn!(folder = %folder.display(), "a folder could not be removed; the next start removes it");
}

impl Host {
    pub(crate) fn rules(&self) -> Rules {
        Rules {
            daemon: self.0.daemon,
            blocked_hosts: self.0.settings.read().blocked_hosts.clone(),
        }
    }

    /// Starts a browser and holds it to the address rules before it opens anything.
    pub(crate) async fn start_chrome(
        &self,
        kind: chrome::Kind,
        until: Instant,
    ) -> Result<Arc<Chrome>> {
        if self.is_ending() {
            return Err(Error::new(
                Kind::Ended,
                "The daemon is ending; it is back in a moment. Call again.",
            ));
        }
        let shared = matches!(kind, chrome::Kind::Shared(_));
        let limit = until.saturating_duration_since(Instant::now());
        // For what the guard does not see: WebSocket, and pages that Chrome loads ahead.
        let closed = [format!("--host-resolver-rules={}", self.rules().resolver())];
        let starting = self.0.launcher.start_with(kind, limit, &closed);
        let started = match starting.await {
            Ok(started) => started,
            Err(broken) => {
                let tried = broken.tried.join("; ");
                self.0.store.log(
                    LogKind::Repair,
                    "",
                    "",
                    &format!("no browser started: {tried}"),
                );
                return Err(Error::new(Kind::Browser, broken.to_string()));
            }
        };
        if let Some(line) = &started.repaired {
            self.0.store.log(LogKind::Repair, "", "", line);
        }
        let browser = started.browser;
        let guard = match Guard::new(browser.conn(), self.rules()).await {
            Ok(guard) => guard,
            Err(e) => {
                browser.kill();
                return Err(e.during("The browser started and then failed"));
            }
        };
        Ok(Arc::new(Chrome {
            browser,
            guard,
            started: store::now(),
            shared,
            seats: Mutex::new(Seats {
                taken: 0,
                leaving: false,
                empty: store::now(),
            }),
        }))
    }

    /// A context in a shared browser.
    pub(crate) async fn seat(&self, until: Instant) -> Result<(Arc<Chrome>, String)> {
        let late = || {
            Error::new(
                Kind::Browser,
                "No browser was ready in time: this computer has much to do. Call again.",
            )
        };
        let mut shared = timeout_at(until, self.0.chromes.shared.lock())
            .await
            .map_err(|_| late())?;
        loop {
            shared.retain(|c| !c.conn().is_closed());
            // The fullest, so that the others empty and can go.
            let free = shared.iter().filter(|c| c.has_seat());
            let chrome = match free.max_by_key(|c| c.seats.lock().taken) {
                Some(chrome) => chrome.clone(),
                None => {
                    let chrome = self.start_shared(until).await?;
                    shared.push(chrome.clone());
                    chrome
                }
            };
            chrome.seats.lock().taken += 1;
            match chrome.new_context().await {
                Ok(context) => {
                    if !shared.iter().any(|c| c.has_seat()) {
                        self.warm();
                    }
                    return Ok((chrome, context));
                }
                // It hangs, is on its way out, or was only slow. The sessions it has stay in it unless it
                // is lost.
                Err(e) => {
                    shared.retain(|c| !Arc::ptr_eq(c, &chrome));
                    self.0.store.log(
                        LogKind::Repair,
                        "",
                        "",
                        &format!("a shared browser takes no more sessions: {e}"),
                    );
                    tokio::spawn(chrome.give_up());
                    if Instant::now() >= until {
                        return Err(late());
                    }
                }
            }
        }
    }

    async fn start_shared(&self, until: Instant) -> Result<Arc<Chrome>> {
        let folder = self.0.data.join("pool").join(store::new_id("", 8));
        self.start_chrome(chrome::Kind::Shared(folder), until).await
    }

    /// Has a shared browser with a free seat ready, so that a session opens at once.
    pub(crate) fn warm(&self) {
        let host = self.clone();
        tokio::spawn(async move {
            let mut shared = host.0.chromes.shared.lock().await;
            shared.retain(|c| !c.conn().is_closed());
            if shared.iter().any(|c| c.has_seat()) || host.is_ending() {
                return;
            }
            match host.start_shared(Instant::now() + crate::START).await {
                Ok(chrome) => shared.push(chrome),
                Err(e) => tracing::warn!("no shared browser was made ready: {e}"),
            }
        });
    }

    /// The shared browsers that take sessions, also those that have none; waits for one that starts.
    pub(crate) async fn shared(&self) -> Vec<Arc<Chrome>> {
        self.0.chromes.shared.lock().await.clone()
    }

    /// Lets go of shared browsers: those `old` says so of, and one nobody has used since `unused`.
    pub(crate) async fn retire_shared(&self, old: impl Fn(&Chrome) -> bool, unused: i64) {
        // One is starting: there is a next time.
        let Ok(mut shared) = self.0.chromes.shared.try_lock() else {
            return;
        };
        let mut ending = Vec::new();
        shared.retain(|c| {
            let empty = {
                let seats = c.seats.lock();
                seats.taken == 0 && seats.empty < unused
            };
            if !empty && !old(c) {
                return true;
            }
            if c.retire() {
                ending.push(c.clone());
            }
            false
        });
        drop(shared);
        for chrome in ending {
            tokio::spawn(chrome.end());
        }
    }

    /// Ends every shared browser: the sessions in them have been put to sleep.
    pub(crate) async fn end_shared(&self) {
        let all = std::mem::take(&mut *self.0.chromes.shared.lock().await);
        let ends = all.into_iter().map(Chrome::end);
        futures::future::join_all(ends).await;
    }

    pub fn running(&self) -> Running {
        let mut now = Running {
            shared: self.0.chromes.shared.try_lock().map_or(0, |all| all.len()),
            ..Running::default()
        };
        for session in self.0.sessions.lock().values() {
            if session.runtime().is_some() {
                now.sessions += 1;
            } else {
                now.asleep += 1;
            }
            now.used = now.used.max(session.state().row.used);
            now.busy |= session.try_turn().is_none();
        }
        now
    }
}
