//! What every action does first: its element in view, visible, at rest, and hit by the pointer.

mod explain;
mod focus;
mod held;
mod landed;
mod names;
mod need;

use std::sync::Arc;
use std::time::Duration;

use serde::{Deserialize, Serialize};
use serde_json::{Value, json};
use tokio::sync::OwnedMutexGuard;
use tokio::time::Instant;

use crate::error::fail;
use crate::frames::Frame;
use crate::refs::Element;
use crate::world::{Arg, Object, World};
use crate::{Error, Kind, Page, Result};

pub use held::{Button, Modifier};
pub(crate) use held::{Held, bits};
pub(crate) use landed::tab_gone;
pub(crate) use names::Equal;
pub(crate) use need::Need;
pub use need::{Acted, Point};

/// The time one action has, all it waits for included.
pub(crate) const LIMIT: Duration = Duration::from_millis(if cfg!(test) { 1000 } else { 5000 });
/// Between two looks that did not find the element ready.
const PAUSE: Duration = Duration::from_millis(if cfg!(test) { 5 } else { 50 });
/// How long an equal element may take to come in place of one that went.
const REPLACED: Duration = Duration::from_millis(if cfg!(test) { 60 } else { 1000 });
/// How long the page may take to say what an error tells about it.
const EXPLAIN: Duration = Duration::from_secs(2);

/// A function of ours for the page, with what they share in reach.
macro_rules! script {
    ($file:literal) => {
        concat!(
            "function(...args) {\n",
            include_str!(concat!(env!("CARGO_MANIFEST_DIR"), "/src/js/lib.js")),
            "\nreturn (",
            include_str!(concat!(env!("CARGO_MANIFEST_DIR"), "/src/js/", $file)),
            "\n).apply(this, args)\n}"
        )
    };
}
pub(crate) use script;

const LOOK: &str = script!("look.js");
const THROUGH: &str = script!("through.js");
const SCROLL_TO: &str = script!("scroll_to.js");
const SCROLL_PLACE: &str = script!("scroll_place.js");
const CONTROL_AT: &str = script!("control_at.js");

/// Where an element is put in turn, so that nothing that keeps its place lies over it.
const BLOCKS: [&str; 4] = ["center", "end", "start", "nearest"];
const PARTS: [f64; 4] = [0.5, 0.8, 0.2, 0.65];
/// The most scrolls of one action.
const SCROLLS: usize = 8;

/// An element that is ready, and where it is acted on, in the tab's view.
pub(crate) struct Spot {
    pub(crate) element: Element,
    pub(crate) object: Object,
    pub(crate) x: f64,
    pub(crate) y: f64,
    pub(crate) area: [f64; 4],
    pub(crate) via: Option<String>,
    pub(crate) again: bool,
    /// Where the link it is or is in goes.
    pub(crate) link: String,
    /// The browser itself would drag it.
    pub(crate) draggable: bool,
    /// It is an option of a select, which has no place of its own.
    pub(crate) option: bool,
}

impl Spot {
    pub(crate) fn acted(&self) -> Acted {
        Acted {
            what: self.element.what.clone(),
            via: self.via.clone(),
            again: self.again,
            navigated: false,
        }
    }
}

/// What a look found.
#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
struct Look {
    state: String,
    points: Vec<[f64; 2]>,
    r#box: [f64; 4],
    via: bool,
    sticky: bool,
    link: String,
    draggable: bool,
    /// The place in the box of the element that holds the frame.
    inner: [f64; 2],
}

/// What the last whole look found not ready, for the error.
#[derive(Default)]
struct Seen {
    state: String,
    at: [f64; 2],
    /// The element that was looked at and its frame: the element itself, or what holds its frame.
    on: Option<(Object, Arc<Frame>)>,
}

/// One action's dealings with the page. Dropped, it lets go of the buttons and keys it still holds.
pub(crate) struct Act {
    pub(crate) page: Page,
    pub(crate) world: World,
    pub(crate) end: Instant,
    /// Its name for whoever watches.
    pub(crate) tool: &'static str,
    pub(crate) held: Held,
    /// One action at a time: also while what one held is let go.
    turn: Option<OwnedMutexGuard<()>>,
}

impl Act {
    pub(crate) async fn begin(page: &Page, tool: &'static str) -> Result<Act> {
        page.no_dialog()?;
        let end = Instant::now() + LIMIT;
        let turn = page.parts().pointer.lock().turn.clone();
        let Ok(turn) = tokio::time::timeout_at(end, turn.lock_owned()).await else {
            fail!(
                TimedOut,
                "the page still has not answered the action before this one: wait with browser_wait, or load it again with browser_navigate"
            );
        };
        Ok(Act {
            page: page.clone(),
            world: page.world("act"),
            end: Instant::now() + LIMIT,
            tool,
            held: Held::default(),
            turn: Some(turn),
        })
    }

    /// Gives the next of several steps a time of its own.
    pub(crate) fn renew(&mut self) {
        self.end = Instant::now() + LIMIT;
    }

    /// Brings an element into view and waits until it can be acted on.
    pub(crate) async fn ready(
        &mut self,
        name: &str,
        need: Need,
        at: Option<Point>,
    ) -> Result<Spot> {
        let mut seen = Seen::default();
        let (page, end) = (self.page.clone(), self.end);
        let work = self.until_ready(name, need, at, &mut seen);
        let done = tokio::select! {
            done = tokio::time::timeout_at(end, page.unless_dialog(work)) => done,
            () = page.gone() => return Err(tab_gone()),
        };
        match done {
            Ok(done) => {
                let spot = done??;
                page.aim(self.tool, &spot);
                Ok(spot)
            }
            Err(_) => {
                let element = page.element(name)?;
                let explained =
                    tokio::time::timeout(EXPLAIN, self.explain(name, &element, &seen)).await;
                Err(explained.unwrap_or_else(|_| {
                    Error::new(
                        Kind::TimedOut,
                        format!("{name} ({}): the page does not answer", element.what),
                    )
                }))
            }
        }
    }

    /// Tells who watches of an element that is acted on without the pointer, and may have no place at all.
    pub(crate) async fn aim_at(&mut self, name: &str) {
        if !self.page.is_watched() {
            return;
        }
        let page = self.page.clone();
        let mut seen = Seen::default();
        let look = self.until_ready(name, Need::SEEN, None, &mut seen);
        if let Ok(Ok(spot)) = tokio::time::timeout(PAUSE * 2, look).await {
            page.aim(self.tool, &spot);
        }
    }

    async fn until_ready(
        &mut self,
        name: &str,
        need: Need,
        at: Option<Point>,
        seen: &mut Seen,
    ) -> Result<Spot> {
        let mut element = self.page.element(name)?;
        let mut object = None;
        let mut again = false;
        let mut went = None;
        let mut scrolls = 0;
        loop {
            let look = self.look(name, &element, &mut object, need, at).await?;
            let mut state = look.state.as_str();
            if state == "gone" {
                object = None;
                // A page that went took the ref with it, and says so.
                self.page.element(name)?;
                let equal = self.equal(&element).await;
                if let Equal::One(node) = equal {
                    element = self.page.moved(&element, node);
                    again = true;
                } else if went.get_or_insert_with(Instant::now).elapsed() <= REPLACED {
                    tokio::time::sleep(PAUSE).await;
                } else if let Equal::Other(other) = equal {
                    fail!(
                        StaleRef,
                        "{name} ({}) is gone from the page. {other} is called the same and is another one: use it only if it is the one you mean",
                        element.what
                    );
                } else {
                    fail!(
                        StaleRef,
                        "{name} ({}) is gone from the page and nothing took its place for certain: take a new snapshot",
                        element.what
                    );
                }
                continue;
            }
            went = None;
            let Some(own) = object.clone() else { continue };
            if state == "beside" {
                let at = at.unwrap_or(Point { x: 0.0, y: 0.0 });
                fail!(
                    Argument,
                    "x, y {}, {} is outside {name} ({}), whose box is {:.0} x {:.0} px: x and y count from its top-left corner",
                    at.x,
                    at.y,
                    element.what,
                    look.r#box[2],
                    look.r#box[3]
                );
            }
            let mut spot = Spot {
                x: 0.0,
                y: 0.0,
                area: look.r#box,
                via: None,
                again,
                link: look.link.clone(),
                draggable: look.draggable,
                option: state == "option",
                object: own.clone(),
                element: element.clone(),
            };
            if spot.option {
                return Ok(spot);
            }
            // Without a hit to make, the scroll was for whoever watches.
            if state == "outside" && !need.hit && scrolls > 0 {
                state = "ok";
            }
            let mut failed = Seen {
                state: state.to_string(),
                at: look.points.first().copied().unwrap_or_default(),
                on: Some((own.clone(), element.frame.clone())),
            };
            let mut stopped = look.clone();
            if state == "ok" {
                match self.out_of_frames(&element, &look, need, scrolls).await? {
                    Ok((point, area)) => {
                        if look.via {
                            let [x, y] = look.points[0];
                            spot.via = self.control_at(&own, &element.frame, x, y).await;
                        }
                        (spot.x, spot.y, spot.area) = (point[0], point[1], area);
                        return Ok(spot);
                    }
                    Err((around, found)) => {
                        failed = Seen {
                            state: found.state.clone(),
                            at: found.points.first().copied().unwrap_or_default(),
                            on: Some(around),
                        };
                        stopped = found;
                    }
                }
            }
            let scroll = failed.state == "outside" || (failed.state == "covered" && stopped.sticky);
            let holder = failed.on.clone().filter(|(on, _)| on.id != own.id);
            *seen = failed;
            if scroll && scrolls < SCROLLS {
                self.scroll(&element, &own, holder, &stopped, at, scrolls)
                    .await?;
                scrolls += 1;
            } else if seen.state != "moving" {
                tokio::time::sleep(PAUSE).await;
            }
        }
    }

    /// Looks at an element once; one that cannot be reached is gone.
    async fn look(
        &mut self,
        name: &str,
        element: &Element,
        object: &mut Option<Object>,
        need: Need,
        at: Option<Point>,
    ) -> Result<Look> {
        let gone = || Look {
            state: "gone".into(),
            ..Look::default()
        };
        if object.is_none() {
            match self.world.element(name, element).await {
                Ok(found) => *object = Some(found),
                Err(e) if e.kind == Kind::StaleRef => {
                    // Our world may be the one that went, with a document that was replaced.
                    self.world = self.page.world("act");
                    return Ok(gone());
                }
                Err(e) => return Err(e),
            }
        }
        let on = object.as_ref().expect("it was just found");
        // What lies over the frame may cover the first place.
        let many = if element.frame.parent.is_some() { 6 } else { 1 };
        let args = [value(&need), value(&at), Arg::from(many)];
        match self.world.call(on, LOOK, &args).await {
            Err(e) if e.kind == Kind::Browser => {
                tracing::debug!(error = %e, "a look at an element failed");
                self.world = self.page.world("act");
                Ok(gone())
            }
            look => look,
        }
    }

    /// Follows places in an element's frame out to the tab's view. The inner error is what stops the
    /// pointer on the way: the element that holds the frame, its own frame, and what was found there.
    #[allow(clippy::type_complexity)]
    async fn out_of_frames(
        &self,
        element: &Element,
        look: &Look,
        need: Need,
        scrolls: usize,
    ) -> Result<std::result::Result<([f64; 2], [f64; 4]), ((Object, Arc<Frame>), Look)>> {
        let (mut points, mut area) = (look.points.clone(), look.r#box);
        let mut frame = element.frame.clone();
        while let Some((around, holder)) = frame.parent.clone() {
            let on = self.world.node(&around.session, &around.id, holder).await?;
            let args = [value(&points), value(&area), value(&need)];
            let out: Look = self.world.call(&on, THROUGH, &args).await?;
            let passes = out.state == "ok" || (out.state == "outside" && !need.hit && scrolls > 0);
            if !passes || out.points.is_empty() {
                return Ok(Err(((on, around), out)));
            }
            (points, area) = (out.points, out.r#box);
            frame = around;
        }
        Ok(Ok((points.first().copied().unwrap_or_default(), area)))
    }

    /// Brings an element, or the place in the holder of its frame, to where the pointer may meet it.
    async fn scroll(
        &self,
        element: &Element,
        own: &Object,
        holder: Option<(Object, Arc<Frame>)>,
        look: &Look,
        at: Option<Point>,
        turn: usize,
    ) -> Result<()> {
        let into_view = |session: cdp::Session, target: Value, x: f64, y: f64| async move {
            let mut params = target;
            params["rect"] = json!({"x": x, "y": y, "width": 1, "height": 1});
            session.tell("DOM.scrollIntoViewIfNeeded", params).await
        };
        let done = match (holder, at) {
            (Some((on, _)), _) if look.state == "outside" => {
                let [x, y] = look.inner;
                into_view(on.session.0.clone(), json!({"objectId": on.id}), x, y)
                    .await
                    .map_err(Error::from)
            }
            (Some((on, _)), _) => {
                let args = [
                    Arg::from(look.inner[1]),
                    Arg::from(PARTS[turn % PARTS.len()]),
                ];
                self.world
                    .call::<Value>(&on, SCROLL_PLACE, &args)
                    .await
                    .map(drop)
            }
            (None, Some(at)) if look.state == "outside" => into_view(
                element.frame.session.clone(),
                json!({"backendNodeId": element.node}),
                at.x,
                at.y,
            )
            .await
            .map_err(Error::from),
            (None, _) => {
                let block = Arg::from(BLOCKS[turn % BLOCKS.len()]);
                self.world
                    .call::<Value>(own, SCROLL_TO, &[block])
                    .await
                    .map(drop)
            }
        };
        match done {
            // An element without a box is not scrolled to; the next look says so.
            Err(e) if e.kind == Kind::Browser => Ok(()),
            done => done,
        }
    }

    async fn control_at(&self, on: &Object, frame: &Arc<Frame>, x: f64, y: f64) -> Option<String> {
        let args = [Arg::from(x), Arg::from(y)];
        let control = self.world.call_object(on, CONTROL_AT, &args).await.ok()??;
        match self.describe(frame, &control).await {
            Some(named) => Some(named.to_string()),
            None => self.tag(&control).await,
        }
    }
}

pub(crate) fn value(of: &impl Serialize) -> Arg {
    Arg(serde_json::to_value(of).unwrap_or(Value::Null))
}

#[cfg(test)]
pub(crate) mod tests;
