use std::sync::Arc;
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::time::Duration;

use page::{Aim, Error, Kind, Lost, Tabs, Watching};
use parking_lot::Mutex;
use serde::Deserialize;
use serde_json::json;
use tokio::sync::watch;
use tokio::time::Instant;

use crate::chromes::Chrome;
use crate::room::Place;
use crate::{Event, Host, Result};

/// A page that answers nothing for twice this long hangs.
const BUSY: Duration = Duration::from_secs(5);

/// What carries a session: its tabs in a browser of its own, or in a context of a shared one.
pub(crate) struct Runtime {
    pub(crate) number: u64,
    pub(crate) chrome: Arc<Chrome>,
    /// `None` when the browser is its own.
    pub(crate) context: Option<String>,
    pub(crate) tabs: Tabs,
    /// Where the last action landed.
    pub(crate) aimed: Arc<Mutex<Option<[f64; 4]>>>,
    /// Who is told of it. Ends with this.
    _aims: Watching,
    /// Why it cannot be used any more.
    lost: watch::Sender<Option<String>>,
    ended: AtomicBool,
    place: Mutex<Option<Place>>,
}

impl Runtime {
    pub(crate) fn lost(&self) -> Option<String> {
        let lost = self.lost.borrow().clone();
        lost.or_else(|| {
            let closed = self.chrome.conn().is_closed();
            closed.then(|| "Its browser ended on its own".to_string())
        })
    }

    pub(crate) async fn when_lost(&self) -> String {
        let mut lost = self.lost.subscribe();
        let told = async {
            let why = lost.wait_for(Option::is_some).await;
            why.ok().and_then(|why| why.clone())
        };
        tokio::select! {
            Some(why) = told => why,
            () = self.chrome.conn().closed() => "Its browser ended on its own".to_string(),
        }
    }

    /// Returns when a call has run for a while and its browser does not answer any more. It is killed: with
    /// it go all its sessions, which come back in another one with their next call.
    pub(crate) async fn when_hung(&self, patience: Duration) -> String {
        let mut wait = patience;
        loop {
            tokio::time::sleep(wait).await;
            if !self.chrome.answers().await && !self.chrome.answers().await {
                let why = "Its browser did not answer any more and was ended".to_string();
                self.lost.send_replace(Some(why.clone()));
                self.chrome.browser.kill();
                return why;
            }
            self.free().await;
            wait = patience / 2;
        }
    }

    /// Frees the selected page of a script that never ends, and ends the page when it cannot be stopped.
    pub(crate) async fn free(&self) {
        let page = self.tabs.selected();
        // Twice: a page may be busy for a while, and its answer just late.
        if self.lost().is_some() || !page.hangs(BUSY).await || !page.hangs(BUSY).await {
            return;
        }
        if page.stop_script().await {
            page.notice(
                "a script of the page ran without an end and was stopped: load the page again if it misbehaves",
            );
        } else {
            page.crash().await;
        }
    }

    /// Lets go of the browser; true when one of its own wrote its cookies. Not on a caller's time, who may
    /// hang up.
    pub(crate) async fn end(&self) -> bool {
        if self.ended.swap(true, Ordering::SeqCst) {
            return false;
        }
        self.tabs.detach().await;
        let in_order = match &self.context {
            Some(context) => {
                self.chrome.leave(context).await;
                true
            }
            None => self.chrome.clone().end().await,
        };
        self.place.lock().take();
        in_order
    }
}

impl Host {
    /// A browser with one empty tab: on the profile, or without one in a context of a shared browser.
    pub(crate) async fn start_runtime(
        &self,
        session: &str,
        profile: Option<&str>,
        until: Instant,
    ) -> Result<Arc<Runtime>> {
        let place = self.room(until).await?;
        let (chrome, context) = match profile {
            Some(id) => {
                let folder = self.0.data.join("profiles").join(id);
                let chrome = self
                    .start_chrome(chrome::Kind::Profile(folder), until)
                    .await?;
                (chrome, None)
            }
            None => {
                let (chrome, context) = self.seat(until).await?;
                (chrome, Some(context))
            }
        };
        let tabs = match first_tab(&chrome, context.as_deref()).await {
            Ok(target) => Tabs::new(chrome.conn(), &target, context.as_deref()).await,
            Err(e) => Err(e),
        };
        let tabs = match tabs {
            Ok(tabs) => tabs,
            Err(e) => {
                match &context {
                    Some(context) => chrome.leave(context).await,
                    None => {
                        chrome.end().await;
                    }
                }
                return Err(e.during("The browser started and then failed"));
            }
        };
        let aimed: Arc<Mutex<Option<[f64; 4]>>> = Arc::default();
        let aims = {
            let (host, session, aimed) = (self.clone(), session.to_string(), aimed.clone());
            tabs.on_aim(move |aim: Aim| {
                *aimed.lock() = Some(aim.r#box);
                host.event(Event::Pointer {
                    id: session.clone(),
                    x: aim.x,
                    y: aim.y,
                    area: Some(aim.r#box),
                    tool: aim.tool.to_string(),
                });
            })
        };
        static NUMBER: AtomicU64 = AtomicU64::new(1);
        let runtime = Arc::new(Runtime {
            number: NUMBER.fetch_add(1, Ordering::Relaxed),
            chrome,
            context,
            tabs: tabs.clone(),
            aimed,
            _aims: aims,
            lost: watch::Sender::new(None),
            ended: AtomicBool::new(false),
            place: Mutex::new(Some(place)),
        });
        let follows = Arc::downgrade(&runtime);
        tokio::spawn(async move {
            let why = match tabs.lost().await {
                Lost::Crashed => "Its page crashed the browser's process",
                Lost::Closed => "Its last tab closed itself",
                Lost::Detached | Lost::Browser => "Its browser ended on its own",
            };
            let why = why.to_string();
            if let Some(runtime) = follows.upgrade() {
                runtime.lost.send_replace(Some(why));
            }
        });
        Ok(runtime)
    }
}

/// The tab a session begins with: the one a browser of its own opened, or a new one in its context.
async fn first_tab(chrome: &Chrome, context: Option<&str>) -> Result<String> {
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Targets {
        target_infos: Vec<Target>,
    }
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Target {
        target_id: String,
        r#type: String,
    }
    #[derive(Deserialize)]
    #[serde(rename_all = "camelCase")]
    struct Made {
        target_id: String,
    }
    let browser = chrome.conn().browser();
    if context.is_none() {
        let targets: Targets = browser.call("Target.getTargets", ()).await?;
        let page = targets
            .target_infos
            .into_iter()
            .find(|t| t.r#type == "page");
        if let Some(page) = page {
            return Ok(page.target_id);
        }
    }
    let mut wanted = json!({"url": "about:blank"});
    if let Some(context) = context {
        wanted["browserContextId"] = context.into();
        // Without a window of its own it would be a tab of another session's.
        wanted["newWindow"] = true.into();
    }
    let made: Made = browser
        .call("Target.createTarget", wanted)
        .await
        .map_err(|e| Error::new(Kind::Browser, e.to_string()))?;
    Ok(made.target_id)
}
