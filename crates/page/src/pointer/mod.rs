//! Click, hover, scroll and drag.

mod drag;
mod scroll;

use std::sync::Arc;
use std::time::Duration;

use serde::Deserialize;
use serde_json::{Value, json};
use tokio::sync::Notify;
use tokio::time::Instant;

pub use crate::act::{Button, Modifier};
pub use drag::{Drag, Dragged};
pub use scroll::{Direction, Scroll, Scrolled, Wheel};

use crate::act::{Act, Acted, Need, Point, Spot, bits};
use crate::error::fail;
use crate::{Page, Result, bare, tabs};

/// How long a page may take to answer a click it got late in an action's time.
const TAKES: Duration = Duration::from_millis(if cfg!(test) { 300 } else { 3000 });
/// How long a click that led nowhere waits for the download it may have begun.
const DOWNLOAD: Duration = Duration::from_millis(if cfg!(test) { 200 } else { 750 });

#[derive(Default)]
pub(crate) struct State {
    /// Held by the action that runs.
    pub(crate) turn: Arc<tokio::sync::Mutex<()>>,
    /// The session's tabs, this one among them.
    pub(crate) tabs: tabs::Weak,
    /// What the page began to drag, once it did.
    drag: Option<Value>,
    began: Arc<Notify>,
    /// How often the page showed another address without a load, as an app's router does.
    routed: u64,
}

/// Registers handlers, before anything is enabled.
pub(crate) fn listen(page: &Page) {
    let weak = page.weak();
    page.session()
        .on("Input.dragIntercepted", move |e| {
            #[derive(Deserialize)]
            struct Intercepted {
                data: Data,
            }
            // Files are left out: a page hands over none of this computer's.
            #[derive(Deserialize)]
            #[serde(rename_all = "camelCase")]
            struct Data {
                #[serde(default)]
                items: Vec<Value>,
                #[serde(default)]
                drag_operations_mask: i64,
            }
            if let (Some(page), Some(begun)) = (weak.get(), e.read::<Intercepted>()) {
                let mut state = page.parts().pointer.lock();
                state.drag = Some(json!({
                    "items": begun.data.items,
                    "dragOperationsMask": begun.data.drag_operations_mask,
                }));
                state.began.notify_waiters();
            }
        })
        .keep();
    let weak = page.weak();
    page.session()
        .on("Page.navigatedWithinDocument", move |_| {
            if let Some(page) = weak.get() {
                page.parts().pointer.lock().routed += 1;
            }
        })
        .keep();
}

/// How to click; the default is once with the left button in the middle.
#[derive(Clone, Debug, Default)]
pub struct ClickOptions {
    pub at: Option<Point>,
    pub button: Button,
    pub double: bool,
    pub modifiers: Vec<Modifier>,
}

/// How far the page was before an action, to tell what the action led to.
pub(crate) struct Before {
    starts: u64,
    loader: String,
    stirs: u64,
    routed: u64,
}

impl Before {
    pub(crate) fn of(page: &Page) -> Before {
        Before {
            starts: page.starts(),
            loader: page.now().loader.clone(),
            stirs: page.tabs().map_or(0, |tabs| tabs.stirs()),
            routed: page.parts().pointer.lock().routed,
        }
    }

    /// Whether the page began to load another one since, without a wait for one that is about to.
    pub(crate) fn begun(&self, page: &Page) -> bool {
        page.starts() != self.starts
    }

    /// Waits for what the action began, and says whether another page came. `link` is where a clicked link
    /// goes: when it went nowhere, it may be a download, which is given a moment to show.
    pub(crate) async fn settled(&self, page: &Page, link: &str) -> bool {
        let loads = page.settle(self.starts).await;
        {
            let now = page.now();
            if loads && (now.loader != self.loader || now.loading) {
                return true;
            }
        }
        // An app's own router showed the address without a load.
        let routed = page.parts().pointer.lock().routed != self.routed;
        if let Some(tabs) = page.tabs()
            && !routed
            && (loads || leads_elsewhere(page, link).await)
        {
            tabs.stirred(self.stirs, DOWNLOAD).await;
        }
        false
    }
}

/// Whether a link goes to another page than the one that is shown.
async fn leads_elsewhere(page: &Page, link: &str) -> bool {
    let scheme = link.split(':').next().unwrap_or_default();
    if !matches!(scheme, "http" | "https" | "blob" | "data") {
        return false;
    }
    let file = |url: &str| url.split('#').next().unwrap_or_default().to_string();
    let shown = page.unless_dialog(page.raw_info()).await;
    !matches!(shown, Ok(Ok((url, _))) if file(&url) == file(&bare(link)))
}

impl Page {
    /// Clicks an element once it is in view, at rest, enabled and not covered.
    pub async fn click(&self, r: &str, o: &ClickOptions) -> Result<Acted> {
        let mut act = Act::begin(self, "browser_click").await?;
        act.click(r, o).await
    }

    /// Moves the pointer onto an element.
    pub async fn hover(&self, r: &str, at: Option<Point>) -> Result<Acted> {
        let mut act = Act::begin(self, "browser_hover").await?;
        let spot = act.ready(r, Need::HOVER, at).await?;
        act.placed(r, &spot)?;
        let (end, page) = (act.landing(), self.clone());
        Act::landed(&page, end, act.move_to(spot.x, spot.y, 0)).await?;
        Ok(spot.acted())
    }
}

impl Act {
    /// When what is sent now must have been taken.
    pub(crate) fn landing(&self) -> Instant {
        self.end.max(Instant::now() + TAKES)
    }

    /// Refuses an option of a select, which is nowhere for the pointer.
    pub(crate) fn placed(&self, r: &str, spot: &Spot) -> Result<()> {
        if spot.option {
            fail!(
                Argument,
                "{r} ({}) is an option of a select, which the pointer does not reach: browser_select chooses it",
                spot.element.what
            );
        }
        Ok(())
    }

    pub(crate) async fn click(&mut self, r: &str, o: &ClickOptions) -> Result<Acted> {
        let before = Before::of(&self.page);
        let spot = self.ready(r, Need::CLICK, o.at).await?;
        let mut acted = spot.acted();
        if o.button == Button::Middle {
            self.may_paste(r, &spot).await?;
        }
        if spot.option {
            self.take_option(&spot).await?;
        } else if !self.click_at(spot.x, spot.y, o).await? {
            return Ok(acted);
        }
        acted.navigated = before.settled(&self.page, &spot.link).await;
        Ok(acted)
    }

    /// False when the click opened a dialog or closed its tab.
    pub(crate) async fn click_at(&mut self, x: f64, y: f64, o: &ClickOptions) -> Result<bool> {
        let (page, end) = (self.page.clone(), self.landing());
        let modifiers = bits(&o.modifiers);
        let work = async {
            self.move_to(x, y, modifiers).await?;
            for count in 1..=if o.double { 2 } else { 1 } {
                self.button_down(x, y, o.button, count, modifiers).await?;
                self.button_up(count, modifiers).await?;
            }
            Ok(())
        };
        Act::landed(&page, end, work).await
    }
}

#[cfg(test)]
mod tests;
