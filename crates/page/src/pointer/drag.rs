//! Drag: HTML drag and drop, lists that follow the pointer, sliders.

use std::time::Duration;

use serde::Deserialize;
use serde_json::{Value, json};
use tokio::time::Instant;

use super::{Before, Button};
use crate::act::{Act, Need, Point, Spot, script};
use crate::error::fail;
use crate::world::{Arg, Object};
use crate::{Page, Result, clean};

const WATCH: &str = script!("drop_watch.js");
const NOTE: &str = script!("note_target.js");

const MAX_STEPS: u32 = 50;
const MAX_PAUSE: Duration = Duration::from_secs(2);
const STEPS: u32 = 10;
/// About a frame: a page that follows the pointer on its frames sees each move.
const STEP: Duration = Duration::from_millis(16);
/// How long the browser may take to say that the page began a drag of its own.
const BEGINS: Duration = Duration::from_millis(if cfg!(test) { 60 } else { 500 });
/// How long the page has to show that it took the drop.
const TAKES: Duration = Duration::from_millis(if cfg!(test) { 250 } else { 500 });
const LOOKS: Duration = Duration::from_millis(if cfg!(test) { 10 } else { 50 });

/// A drag from an element onto another, or by a distance.
#[derive(Clone, Debug, Default)]
pub struct Drag {
    pub from: String,
    pub to: Option<String>,
    /// In the box of `to`, instead of its middle.
    pub at: Option<Point>,
    /// Instead of `to`: where it ends, counted from where it starts.
    pub by: Option<Point>,
    /// Moves on the way.
    pub steps: Option<u32>,
    /// How long it rests at the end before it lets go.
    pub pause: Duration,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Dragged {
    pub from: String,
    /// `None` for a drag by a distance.
    pub to: Option<String>,
    /// Whether the page did something with it; `None` when that is not known.
    pub took: Option<bool>,
    /// The same in words: "the page took the drop".
    pub how: String,
    pub navigated: bool,
}

/// What a drag did to what was dragged, to its target and to the page.
#[derive(Clone, Debug, Default, Deserialize)]
#[serde(default)]
struct Effect {
    dropped: bool,
    /// Its value is another, or that of the slider it is a part of.
    valued: bool,
    value: String,
    /// It is in another element, or at another place among those that were beside it.
    sorted: bool,
    moved: bool,
    place: Vec<i64>,
    /// The target has another content, value or place.
    filled: bool,
    gone: bool,
    /// Anything on the page changed.
    changed: bool,
}

impl Drag {
    fn check(&self) -> Result<()> {
        match (&self.to, self.by) {
            (None, None) => fail!(Argument, "give to (a ref), or dx and dy"),
            (Some(_), Some(_)) => fail!(Argument, "give to or dx and dy, not both"),
            (None, Some(_)) if self.at.is_some() => {
                fail!(Argument, "x and y are a point in to's box: give to")
            }
            _ => {}
        }
        if !(1..=MAX_STEPS).contains(&self.steps.unwrap_or(STEPS)) {
            fail!(Argument, "steps is 1 to {MAX_STEPS}");
        }
        if self.pause > MAX_PAUSE {
            fail!(Argument, "pause is at most {} ms", MAX_PAUSE.as_millis());
        }
        Ok(())
    }
}

impl Page {
    /// Presses the mouse on an element, moves it in steps to where it ends and lets go.
    pub async fn drag(&self, o: &Drag) -> Result<Dragged> {
        o.check()?;
        let mut act = Act::begin(self, "browser_drag").await?;
        let mut noted = false;
        if let Some(to) = &o.to {
            // The target first: the source then scrolls only when it must, and both are in view if they can be.
            let tool = std::mem::take(&mut act.tool);
            let target = act.ready(to, Need::SEEN, None).await?;
            act.placed(to, &target)?;
            act.may_drop(to, &target).await?;
            act.tool = tool;
            let note = act.world.call::<Value>(&target.object, NOTE, &[]);
            noted = act.timely(note).await.is_ok();
        }
        let need = Need {
            thumb: true,
            ..Need::HOVER
        };
        let from = act.ready(&o.from, need, None).await?;
        act.placed(&o.from, &from)?;
        act.may_drag(&o.from, &from).await?;
        if let Some(by) = o.by {
            self.inside(o, &from, by)?;
        }
        let args = [Arg::from(true), Arg::from(noted)];
        let first = act.world.call::<Option<Effect>>(&from.object, WATCH, &args);
        let watched = act.timely(first).await.is_ok();
        self.parts().pointer.lock().drag = None;
        act.renew();
        act.end += o.pause;
        let before = Before::of(self);
        act.held.intercepts = true;
        act.input("Input.setInterceptDrags", json!({"enabled": true}))
            .await?;
        let to = self
            .timed(act.end, act.carry(o, &from))
            .await
            .map_err(|e| e.during("the drag was given up and the button let go"))?;
        if o.by.is_some() && act.held.drag.is_some() {
            let (x, y) = act.held.place();
            act.may_drop_at(x, y).await?;
        }
        let end = act.landing();
        let whole = Act::landed(self, end, act.let_down()).await?;
        act.held.intercepts = false;
        let stop = act.input("Input.setInterceptDrags", json!({"enabled": false}));
        let _ = self.timed(end, stop).await;
        let (took, how) = if !whole {
            (Some(true), "the page answered with a dialog".to_string())
        } else if !watched {
            (None, String::new())
        } else {
            act.effect(&from.object).await
        };
        Ok(Dragged {
            from: from.element.what,
            to,
            took,
            how,
            navigated: whole && before.settled(self, "").await,
        })
    }

    fn inside(&self, o: &Drag, from: &Spot, by: Point) -> Result<()> {
        let view = self.viewport();
        let (x, y) = (from.x + by.x, from.y + by.y);
        let (w, h) = (f64::from(view.width), f64::from(view.height));
        if x < 0.0 || y < 0.0 || x >= w || y >= h {
            fail!(
                Argument,
                "dx, dy {}, {} from {} ({}) ends outside the view: dx is {:.0} to {:.0} and dy {:.0} to {:.0} from there",
                by.x,
                by.y,
                o.from,
                from.element.what,
                -from.x,
                w - from.x - 1.0,
                -from.y,
                h - from.y - 1.0
            );
        }
        Ok(())
    }

    /// Runs a part of an action that a dialog, the tab's end or the action's time cuts short.
    async fn timed<T>(&self, end: Instant, work: impl Future<Output = Result<T>>) -> Result<T> {
        let done = tokio::select! {
            done = tokio::time::timeout_at(end, self.unless_dialog(work)) => done,
            () = self.gone() => return Err(crate::act::tab_gone()),
        };
        match done {
            Ok(done) => done?,
            Err(_) => fail!(
                TimedOut,
                "the page did not follow the pointer in time: its script is busy. Wait with browser_wait, then try again"
            ),
        }
    }
}

impl Act {
    /// Presses the button on an element and carries it to where the drag ends. The answer names the target.
    async fn carry(&mut self, o: &Drag, from: &Spot) -> Result<Option<String>> {
        let (x, y) = (from.x, from.y);
        self.move_to(x, y, 0).await?;
        self.button_down(x, y, Button::Left, 1, 0).await?;
        // A drag begins once the pointer has moved a few pixels.
        let slides = o.by.is_some_and(|by| by.y == 0.0);
        for step in [2.0, 4.0, 6.0] {
            tokio::time::sleep(STEP).await;
            self.go(x + step, if slides { y } else { y + step }).await?;
        }
        if from.draggable {
            self.begun(BEGINS).await;
        }
        // Only now: a page may make room for what is dragged, and the target may still have to come into view.
        let (x2, y2, what) = match (&o.to, o.by) {
            (Some(to), _) => {
                let tool = self.tool;
                let need = Need {
                    still: true,
                    ..Need::SEEN
                };
                let to = self.ready(to, need, o.at).await?;
                self.tool = tool;
                let (x2, y2) = match o.at {
                    Some(_) => (to.x, to.y),
                    None => past_middle(from, &to),
                };
                (x2, y2, Some(to.element.what))
            }
            (None, by) => {
                let by = by.unwrap_or(Point { x: 0.0, y: 0.0 });
                (x + by.x, y + by.y, None)
            }
        };
        let steps = o.steps.unwrap_or(STEPS);
        for i in 1..=steps {
            tokio::time::sleep(STEP).await;
            let part = f64::from(i) / f64::from(steps);
            self.go(x + (x2 - x) * part, y + (y2 - y) * part).await?;
        }
        // A list that moves its items one place a move gets there now.
        for nudge in [1.0, 0.0, 1.0, 0.0] {
            tokio::time::sleep(STEP).await;
            self.go(x2, if slides { y2 } else { y2 - nudge }).await?;
        }
        tokio::time::sleep(o.pause).await;
        self.go(x2, y2).await?;
        Ok(what)
    }

    /// Moves what is held: as the browser's own drag once the page began one.
    async fn go(&mut self, x: f64, y: f64) -> Result<()> {
        let begun = self.page.parts().pointer.lock().drag.take();
        let enters = begun.is_some();
        if enters {
            self.held.drag = begun;
        }
        let Some(data) = self.held.drag.clone() else {
            return self.move_to(x, y, 0).await;
        };
        self.held.at(x, y);
        if enters {
            self.drag_event("dragEnter", x, y, &data).await?;
        }
        self.drag_event("dragOver", x, y, &data).await
    }

    async fn drag_event(&self, kind: &str, x: f64, y: f64, data: &Value) -> Result<()> {
        self.input(
            "Input.dispatchDragEvent",
            json!({"type": kind, "x": x, "y": y, "data": data}),
        )
        .await
    }

    /// Waits for the page to begin a drag of its own.
    async fn begun(&self, limit: Duration) {
        let began = self.page.parts().pointer.lock().began.clone();
        let told = began.notified();
        tokio::pin!(told);
        told.as_mut().enable();
        if self.page.parts().pointer.lock().drag.is_none() {
            let _ = tokio::time::timeout(limit, told).await;
        }
    }

    async fn let_down(&mut self) -> Result<()> {
        if let Some(data) = self.held.drag.take() {
            let (x, y) = self.held.place();
            self.drag_event("drop", x, y, &data).await?;
        }
        self.button_up(1, 0).await
    }

    /// Reads whether the page took it, until it shows that it did.
    async fn effect(&self, on: &Object) -> (Option<bool>, String) {
        let end = Instant::now() + TAKES;
        let mut place = Vec::new();
        loop {
            let args = [Arg::from(false), Arg::from(false)];
            let read = self.world.call::<Option<Effect>>(on, WATCH, &args);
            let Ok(Ok(Some(now))) = tokio::time::timeout_at(end + TAKES, read).await else {
                return (None, String::new());
            };
            if now.dropped {
                return (Some(true), "the page took the drop".into());
            }
            if now.valued {
                let value = clean(&self.page.scrub(&now.value), 40);
                let how = match value.is_empty() {
                    true => "a value in it changed".into(),
                    false => format!("its value is now {value}"),
                };
                return (Some(true), how);
            }
            if now.sorted {
                return (
                    Some(true),
                    "the page put it in another place among its elements".into(),
                );
            }
            // One that slides back to where it was is on its way, not moved.
            if now.moved && now.place == place {
                return (Some(true), "the element is in another place".into());
            }
            if now.filled {
                return (Some(true), "the page changed what the target holds".into());
            }
            if Instant::now() >= if now.moved { end + TAKES } else { end } {
                return match now {
                    Effect { gone: true, .. } => (
                        None,
                        "the page drew the element anew, so whether it took the drag is not known: take a new snapshot to see where it is".into(),
                    ),
                    Effect { changed: true, .. } => (
                        None,
                        "whether the page took it is not known: no drop event, the element is where it was, and something else on the page changed".into(),
                    ),
                    _ => (
                        Some(false),
                        "the page did nothing with it: no drop event and nothing changed".into(),
                    ),
                };
            }
            place = now.place;
            tokio::time::sleep(if now.moved { LOOKS * 2 } else { LOOKS }).await;
        }
    }
}

/// Where to let go over a target: its middle, or, over one about as large as what is dragged, a little past
/// it. Such lists make room only once the pointer has passed the middle.
fn past_middle(from: &Spot, to: &Spot) -> (f64, f64) {
    let past = |way: f64, own: f64, size: f64| match size <= own * 1.5 && way.abs() > 1.0 {
        true => way.signum() * size * 0.2,
        false => 0.0,
    };
    let (dx, dy) = (to.x - from.x, to.y - from.y);
    if dx.abs() > dy.abs() {
        (to.x + past(dx, from.area[2], to.area[2]), to.y)
    } else {
        (to.x, to.y + past(dy, from.area[3], to.area[3]))
    }
}
