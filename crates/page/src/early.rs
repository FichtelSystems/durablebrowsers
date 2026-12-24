//! Pictures of the first moments of a page: a skeleton, a flash of the wrong theme. Each is asked for at its
//! time after the navigation began.

use std::sync::Arc;
use std::time::Duration;

use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use parking_lot::Mutex;
use serde_json::{Value, json};
use tokio::sync::watch;
use tokio::time::Instant;

use crate::error::fail;
use crate::sheet::{Tile, sheet};
use crate::{Error, Kind, Page, Result, cast, picture};

#[derive(Default)]
pub(crate) struct State {}

/// Registers handlers, before anything is enabled.
pub(crate) fn listen(_page: &Page) {}

const MOST: usize = 8;
const LAST: Duration = Duration::from_secs(10);
/// The most that one picture may take: until a server answers, Chrome draws nothing new.
const DRAW: Duration = Duration::from_secs(2);
/// How long Chrome has to say that the navigation began.
const BEGIN: Duration = Duration::from_secs(1);

/// A picture of a page while it loads.
#[derive(Debug)]
pub struct EarlyShot {
    /// When it was asked for and when it was taken, after the navigation began.
    pub at: Duration,
    pub taken: Duration,
    pub jpeg: Result<Vec<u8>>,
}

#[derive(Debug)]
pub struct Early {
    /// What `navigate` remarks.
    pub note: Option<String>,
    pub shots: Vec<EarlyShot>,
    /// When the new document took the place of the old, and when it was loaded.
    pub shown: Option<Duration>,
    pub loaded: Option<Duration>,
}

#[derive(Default)]
struct Marks {
    shown: Option<Instant>,
    loaded: Option<Instant>,
}

/// The times of pictures in ms, in order and within the limits.
pub fn early_times(ms: &[u64]) -> Result<Vec<Duration>> {
    if ms.is_empty() || ms.len() > MOST {
        fail!(Argument, "frames takes 1 to {MOST} times in ms");
    }
    let mut at: Vec<Duration> = ms.iter().map(|ms| Duration::from_millis(*ms)).collect();
    at.sort_unstable();
    at.dedup();
    if at.last().is_some_and(|last| *last > LAST) {
        fail!(Argument, "a frame's time is 0 to {} ms", LAST.as_millis());
    }
    Ok(at)
}

impl Page {
    /// Goes to an address and pictures the view at times after the navigation began, also when the page was
    /// loaded before the last of them.
    pub async fn navigate_early(&self, url: &str, ms: &[u64]) -> Result<Early> {
        let at = early_times(ms)?;
        let began = watch::Sender::new(None::<Instant>);
        let mut begun = began.subscribe();
        let marks: Arc<Mutex<Marks>> = Arc::default();
        let main = |page: &Page, frame: &Value| frame.as_str() == Some(&page.main_frame());
        let weak = self.weak();
        let (shown, loaded) = (marks.clone(), marks.clone());
        let _handlers = [
            self.session().on("Page.frameStartedLoading", move |e| {
                if let (Some(page), Some(e)) = (weak.get(), e.read::<Value>())
                    && main(&page, &e["frameId"])
                    && began.borrow().is_none()
                {
                    began.send_replace(Some(Instant::now()));
                }
            }),
            self.session().on("Page.frameNavigated", move |e| {
                if e.read::<Value>()
                    .is_some_and(|e| e["frame"]["parentId"].is_null())
                {
                    shown.lock().shown.get_or_insert_with(Instant::now);
                }
            }),
            self.session().on("Page.loadEventFired", move |_| {
                let mut marks = loaded.lock();
                if marks.shown.is_some() {
                    marks.loaded.get_or_insert_with(Instant::now);
                }
            }),
        ];
        let sent = Instant::now();
        let shoot = async {
            let start = {
                let begun = tokio::time::timeout(BEGIN, begun.wait_for(Option::is_some)).await;
                begun.ok().and_then(|start| *start.ok()?).unwrap_or(sent)
            };
            // Each at its own time: one that Chrome holds back, before anything is drawn, delays no other.
            let shots = at.iter().map(|at| async move {
                tokio::time::sleep_until(start + *at).await;
                EarlyShot {
                    at: *at,
                    taken: start.elapsed(),
                    jpeg: self.early_shot().await,
                }
            });
            (start, futures::future::join_all(shots).await)
        };
        // A navigation that fails ends the pictures too.
        let (note, (start, shots)) =
            tokio::try_join!(self.navigate(url), async { Ok(shoot.await) })?;
        let marks = marks.lock();
        let since = |mark: Option<Instant>| mark.map(|m| m.saturating_duration_since(start));
        Ok(Early {
            note,
            shots,
            shown: since(marks.shown),
            loaded: since(marks.loaded),
        })
    }

    async fn early_shot(&self) -> Result<Vec<u8>> {
        self.may_picture()?;
        if cast::draws_old_document(self) {
            fail!(
                Refused,
                "a secret was filled in this browser, and the page before this one may still be drawn"
            );
        }
        let fills = self.secret_unseen().await?;
        let end = Instant::now() + DRAW;
        let taken = async {
            loop {
                let taken = self
                    .session()
                    .call_within::<Value>(
                        end.saturating_duration_since(Instant::now()),
                        "Page.captureScreenshot",
                        json!({"format": "jpeg", "quality": 50, "optimizeForSpeed": true}),
                    )
                    .await;
                match taken {
                    // The moment in which the new document takes the old one's place.
                    Err(e) if e.says("Not attached to an active page") => {
                        tokio::time::sleep(Duration::from_millis(20)).await;
                    }
                    taken => return taken,
                }
            }
        };
        let taken = match self.unless_dialog(taken).await? {
            Err(cdp::Error::NoAnswer { .. }) => fail!(TimedOut, "the browser drew nothing in time"),
            taken => taken?,
        };
        self.still_unseen(fills).await?;
        BASE64_STANDARD
            .decode(taken["data"].as_str().unwrap_or_default())
            .map_err(|e| Error::new(Kind::Browser, format!("the picture cannot be read: {e}")))
    }
}

impl Early {
    /// The pictures that were taken, in one sheet under their times; `None` when none was.
    pub async fn sheet(&self, width: u32) -> Result<Option<Vec<u8>>> {
        let tiles: Vec<Tile> = self
            .shots
            .iter()
            .filter_map(|shot| {
                Some(Tile {
                    label: format!("{} ms", shot.at.as_millis()),
                    width,
                    jpeg: shot.jpeg.as_ref().ok()?.clone(),
                })
            })
            .collect();
        if tiles.is_empty() {
            return Ok(None);
        }
        picture::aside(move || sheet(&tiles)).await.map(Some)
    }
}
