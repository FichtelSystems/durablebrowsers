//! Scrolling: by a distance, to an element, or one turn of the wheel.

use std::str::FromStr;
use std::time::Duration;

use serde::Deserialize;
use serde_json::{Value, json};
use tokio::time::Instant;

use super::Modifier;
use crate::act::{Act, Need, Point, bits, script, value};
use crate::error::fail;
use crate::world::{Arg, Object};
use crate::{Error, Kind, Page, Result, clean};

const WHERE: &str = script!("scroll_where.js");
const WHEEL_WATCH: &str = script!("wheel_watch.js");
const WHEEL_READ: &str = "function() { return globalThis.wheel || null }";

/// How long a turn of the wheel has to arrive: Chrome scrolls on a thread of its own.
const ARRIVES: Duration = Duration::from_millis(if cfg!(test) { 100 } else { 1000 });
/// After this much of it a page that did not move is scrolled without the wheel.
const SWALLOWED: Duration = Duration::from_millis(if cfg!(test) { 30 } else { 300 });
const PAUSE: Duration = Duration::from_millis(if cfg!(test) { 5 } else { 30 });

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Direction {
    Up,
    Down,
    Left,
    Right,
}

impl Direction {
    fn name(self) -> &'static str {
        match self {
            Direction::Up => "up",
            Direction::Down => "down",
            Direction::Left => "left",
            Direction::Right => "right",
        }
    }
}

impl FromStr for Direction {
    type Err = Error;

    fn from_str(name: &str) -> Result<Direction> {
        use Direction::{Down, Left, Right, Up};
        [Up, Down, Left, Right]
            .into_iter()
            .find(|d| d.name() == name)
            .ok_or_else(|| {
                let name = clean(name, 20);
                Error::new(
                    Kind::Argument,
                    format!("direction {name:?} is not known: it is up, down, left or right"),
                )
            })
    }
}

/// What to scroll. With only a ref the element comes into view.
#[derive(Clone, Debug, Default)]
pub struct Scroll {
    pub r: Option<String>,
    pub direction: Option<Direction>,
    /// Most of the view when it is not given.
    pub pixels: Option<u32>,
    /// One turn of the wheel instead.
    pub wheel: Option<Wheel>,
}

#[derive(Clone, Debug, Default)]
pub struct Wheel {
    /// In the ref's box; its middle, or the middle of the view, when it is not given.
    pub at: Option<Point>,
    pub dx: f64,
    pub dy: f64,
    pub modifiers: Vec<Modifier>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Scrolled {
    /// The ref's element, "" without one.
    pub what: String,
    /// Where the box is now, or what became of the turn: "the page is at 720 of 1100 px". Empty for an
    /// element that was brought into view.
    pub how: String,
}

#[derive(Clone, Copy, Debug, Deserialize, PartialEq)]
struct Place {
    at: i64,
    max: i64,
    page: bool,
}

impl std::fmt::Display for Place {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        let what = if self.page {
            "the page"
        } else {
            "a scrolling box"
        };
        write!(f, "{what} is at {} of {} px", self.at, self.max.max(0))?;
        match self {
            Place { max, .. } if *max <= 0 => f.write_str(" (it does not scroll this way)"),
            Place { at, .. } if *at <= 0 => f.write_str(" (the start)"),
            // With parts of pixels it stops one short.
            Place { at, max, .. } if *at >= max - 1 => f.write_str(" (the end)"),
            _ => Ok(()),
        }
    }
}

impl Page {
    pub async fn scroll(&self, o: &Scroll) -> Result<Scrolled> {
        match (&o.wheel, o.direction, &o.r) {
            (Some(_), None, _) if o.pixels.is_some() => {}
            (Some(_), Some(_), _) => {}
            (Some(wheel), None, r) => return self.wheel(r.as_deref(), wheel).await,
            (None, Some(direction), r) => {
                return self.scroll_by(r.as_deref(), direction, o.pixels).await;
            }
            (None, None, Some(r)) => {
                let mut act = Act::begin(self, "browser_scroll").await?;
                let spot = act.ready(r, Need::SEEN, None).await?;
                act.placed(r, &spot)?;
                return Ok(Scrolled {
                    what: spot.element.what,
                    how: String::new(),
                });
            }
            (None, None, None) => fail!(
                Argument,
                "give a direction (up, down, left, right), a ref to scroll into view, or both"
            ),
        }
        fail!(
            Argument,
            "give a direction (and pixels), or deltaX and deltaY: not both"
        )
    }

    async fn scroll_by(
        &self,
        r: Option<&str>,
        direction: Direction,
        pixels: Option<u32>,
    ) -> Result<Scrolled> {
        let mut act = Act::begin(self, "browser_scroll").await?;
        let (x, y, on, what) = act.over(r, None).await?;
        let view = self.viewport();
        let most = |side: u32| f64::from(side) * 0.8;
        let by = |side| pixels.filter(|p| *p > 0).map_or(most(side), f64::from);
        let (dx, dy) = match direction {
            Direction::Up => (0.0, -by(view.height)),
            Direction::Down => (0.0, by(view.height)),
            Direction::Left => (-by(view.width), 0.0),
            Direction::Right => (by(view.width), 0.0),
        };
        let look = |first: bool, by: f64| {
            let args = [direction.name().into(), first.into(), Arg::from(by)];
            let (act, on) = (&act, &on);
            async move { act.world.call::<Place>(on, WHERE, &args).await }
        };
        let before = look(true, 0.0).await?;
        let mut now = before;
        let work = async {
            act.input("Input.dispatchMouseEvent", turn(x, y, dx, dy, 0))
                .await?;
            // Until it moved and holds still.
            let began = Instant::now();
            let mut swallowed = false;
            while began.elapsed() < ARRIVES {
                tokio::time::sleep(PAUSE).await;
                let next = look(false, 0.0).await?;
                if next == now && now != before {
                    break;
                }
                now = next;
                let room = if dx + dy < 0.0 {
                    now.at > 0
                } else {
                    now.at < now.max
                };
                if now == before && room && !swallowed && began.elapsed() > SWALLOWED {
                    swallowed = true;
                    now = look(false, dx + dy).await?;
                }
            }
            Ok(())
        };
        Act::landed(self, act.landing(), work).await?;
        Ok(Scrolled {
            what,
            how: now.to_string(),
        })
    }

    async fn wheel(&self, r: Option<&str>, wheel: &Wheel) -> Result<Scrolled> {
        if wheel.dx == 0.0 && wheel.dy == 0.0 {
            fail!(Argument, "give deltaX or deltaY");
        }
        if wheel.at.is_some() && r.is_none() {
            fail!(Argument, "x and y are a point in ref's box: give ref");
        }
        #[derive(Clone, Copy, Default, Deserialize)]
        struct Seen {
            seen: bool,
            taken: bool,
        }
        let mut act = Act::begin(self, "browser_scroll").await?;
        let (x, y, on, what) = act.over(r, wheel.at).await?;
        let watched = act.world.call::<Value>(&on, WHEEL_WATCH, &[]).await.is_ok();
        let mut seen = Seen::default();
        let work = async {
            let event = turn(x, y, wheel.dx, wheel.dy, bits(&wheel.modifiers));
            act.input("Input.dispatchMouseEvent", event).await?;
            let began = Instant::now();
            while watched && !seen.seen && began.elapsed() < ARRIVES {
                let read = act.world.call::<Option<Seen>>(&on, WHEEL_READ, &[]).await;
                seen = read.ok().flatten().unwrap_or_default();
                if !seen.seen {
                    tokio::time::sleep(PAUSE).await;
                }
            }
            Ok(())
        };
        Act::landed(self, act.landing(), work).await?;
        let how = match seen {
            _ if !watched => "",
            Seen { taken: true, .. } => "the page took it",
            Seen { seen: true, .. } => "the page let the browser scroll or zoom",
            _ => "no wheel event reached the page",
        };
        Ok(Scrolled {
            what,
            how: how.into(),
        })
    }
}

fn turn(x: f64, y: f64, dx: f64, dy: f64, modifiers: u8) -> Value {
    json!({"type": "mouseWheel", "x": x, "y": y, "deltaX": dx, "deltaY": dy, "modifiers": modifiers})
}

impl Act {
    /// Where the wheel turns, what is there in the page, and the ref's name.
    async fn over(
        &mut self,
        r: Option<&str>,
        at: Option<Point>,
    ) -> Result<(f64, f64, Object, String)> {
        if let Some(r) = r {
            let need = if at.is_some() {
                Need::HOVER
            } else {
                Need::WHEEL
            };
            let spot = self.ready(r, need, at).await?;
            self.placed(r, &spot)?;
            return Ok((spot.x, spot.y, spot.object, spot.element.what));
        }
        let view = self.page.viewport();
        let (x, y) = (f64::from(view.width) / 2.0, f64::from(view.height) / 2.0);
        let (page, end) = (self.page.clone(), self.end);
        let session = page.session();
        let find = async {
            let on = self.world.eval_object(session, "", "document").await?;
            let Some(on) = on else {
                fail!(Browser, "the tab has no page");
            };
            let args = [value(&x), value(&y)];
            let under =
                "function(x, y) { return this.elementFromPoint(x, y) || this.documentElement }";
            Ok(self
                .world
                .call_object(&on, under, &args)
                .await?
                .unwrap_or(on))
        };
        match tokio::time::timeout_at(end, page.unless_dialog(find)).await {
            Ok(found) => Ok((x, y, found??, String::new())),
            Err(_) => fail!(
                TimedOut,
                "the page did not answer: its script is busy. Wait with browser_wait, or load it again with browser_navigate"
            ),
        }
    }
}
