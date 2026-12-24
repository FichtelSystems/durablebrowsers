//! An action's animations, looked at instead of waited for: they are paused before it, then moved to where a
//! picture is wanted. Motion that a script draws is stepped by the page's clock.

use std::sync::Arc;
use std::time::Duration;

use parking_lot::Mutex;
use serde::Deserialize;
use serde_json::json;

use crate::clock::Clock;
use crate::error::fail;
use crate::motion::Motion;
use crate::sheet::{Tile, sheet};
use crate::undo::Undo;
use crate::{MAX_WIDTH, Page, Result, ShotOptions, cast, picture};

mod describe;

pub use describe::Animation;
use describe::Record;

/// The most pictures of one call.
const FRAMES: usize = 8;
/// The most animations followed; the others are counted.
const FOLLOWED: usize = 20;
const EVERY: Duration = Duration::from_millis(50);
const MAX_EVERY: Duration = Duration::from_secs(2);
/// How wide the pictures of a strip are taken: in it they are smaller still.
const IN_STRIP: u32 = 960;

/// Which pictures are taken.
#[derive(Clone, Debug, PartialEq)]
pub enum How {
    /// At these parts of every animation, 0 to 1; empty for the five quarters.
    Positions(Vec<f64>),
    /// By steps of the page's clock; 0 is 50 ms, and 8 pictures.
    Steps { every: Duration, frames: usize },
}

#[derive(Clone, Debug)]
pub struct Animate<'a> {
    /// What to act on; without it, what runs already is looked at.
    pub r: Option<&'a str>,
    /// "click", which "" is too, or "hover".
    pub act: &'a str,
    pub how: How,
    /// The pictures one by one instead of in one strip.
    pub separate: bool,
}

/// What was seen.
#[derive(Clone, Debug, Default)]
pub struct Animated {
    /// What was clicked or pointed at.
    pub acted: Option<String>,
    pub stepped: bool,
    pub animations: Vec<Animation>,
    /// Animations beyond those, which were not followed.
    pub more: usize,
    /// One for every picture.
    pub labels: Vec<String>,
    /// The strip, or the pictures one by one, each under its label.
    pub pictures: Vec<Vec<u8>>,
    /// Motion was off, and was let for this call.
    pub lifted: bool,
}

impl How {
    /// With what was left out, and within the limits.
    fn checked(&self) -> Result<How> {
        match self {
            How::Positions(at) if at.is_empty() => {
                Ok(How::Positions(vec![0.0, 0.25, 0.5, 0.75, 1.0]))
            }
            How::Positions(at) => {
                if at.len() > FRAMES {
                    fail!(Argument, "at most {FRAMES} positions");
                }
                if !at.iter().all(|p| (0.0..=1.0).contains(p)) {
                    fail!(Argument, "a position is 0 to 1");
                }
                Ok(self.clone())
            }
            How::Steps { every, frames } => {
                let every = if every.is_zero() { EVERY } else { *every };
                let frames = if *frames == 0 { FRAMES } else { *frames };
                if every < Duration::from_millis(1) || every > MAX_EVERY {
                    fail!(Argument, "every is 1 to {} ms", MAX_EVERY.as_millis());
                }
                if frames > FRAMES {
                    fail!(Argument, "frames is 1 to {FRAMES}");
                }
                Ok(How::Steps { every, frames })
            }
        }
    }
}

type Records = Arc<Mutex<Vec<Record>>>;

impl Page {
    /// Acts with the page's animations paused, and pictures them where it is asked. The page has its motion
    /// and its clock back afterwards, also when the call fails or is given up.
    pub async fn animate(&self, o: &Animate<'_>) -> Result<Animated> {
        let how = o.how.checked()?;
        let click = match o.act {
            "" | "click" => true,
            "hover" => false,
            _ => fail!(Argument, "do is click or hover"),
        };
        if o.r.is_none() && !o.act.is_empty() {
            fail!(Argument, "do needs a ref to act on");
        }
        self.may_picture()?;
        let mut done = Animated {
            stepped: matches!(how, How::Steps { .. }),
            ..Animated::default()
        };
        // Put back in the opposite order, before the live picture goes on.
        let _hush = cast::hush(self);
        let mut lifted = None;
        if self.moves() == Motion::Off {
            self.set_moves(Motion::Reduced).await?;
            done.lifted = true;
            let page = self.clone();
            lifted = Some(Undo::new(async move {
                let _ = page.set_moves(Motion::Off).await;
            }));
        }
        let paused = self.pause_animations().await?;
        // Before the action, so that a script it starts begins at a time that is held.
        let mut clock = None;
        if done.stepped {
            let held = Clock::start(self).await?;
            let back = held.clone();
            clock = Some((held, Undo::new(async move { back.stop().await })));
        }
        let held = clock.as_ref().map(|(held, _)| held);
        let looked = self.look_at(o, &how, click, held, &paused.0, done);
        let looked = self.unless_dialog(looked).await;
        if let Some((_, back)) = clock {
            back.now().await;
        }
        paused.1.now().await;
        if let Some(back) = lifted {
            back.now().await;
        }
        looked?
    }

    async fn look_at(
        &self,
        o: &Animate<'_>,
        how: &How,
        click: bool,
        clock: Option<&Clock>,
        records: &Records,
        mut done: Animated,
    ) -> Result<Animated> {
        if let Some(r) = o.r {
            let acted = if click {
                self.click(r, &crate::ClickOptions::default()).await?
            } else {
                self.hover(r, None).await?
            };
            done.acted = Some(acted.what);
        }
        // They are announced with the frame that begins them.
        self.two_frames().await;
        // Their events are handled beside this: until no more come.
        let mut known = usize::MAX;
        for _ in 0..10 {
            let now = records.lock().len();
            if now == known {
                break;
            }
            known = now;
            tokio::time::sleep(Duration::from_millis(30)).await;
        }
        let mut list = records.lock().clone();
        done.more = list.len().saturating_sub(FOLLOWED);
        list.truncate(FOLLOWED);
        if list.is_empty() && !done.stepped {
            return Ok(done);
        }
        // They are named at their end: at its start a menu that is about to open is hidden and has no name.
        for record in &list {
            self.seek(record, record.span()).await?;
        }
        self.two_frames().await;
        for record in &list {
            done.animations.push(self.describe(record).await);
        }
        let longest = list.iter().map(Record::span).fold(0.0, f64::max);
        let count = match how {
            How::Positions(at) => at.len(),
            How::Steps { frames, .. } => *frames,
        };
        let options = ShotOptions {
            max_width: if o.separate { MAX_WIDTH } else { IN_STRIP },
            ..ShotOptions::default()
        };
        let mut tiles = Vec::with_capacity(count);
        for i in 0..count {
            let label = match how {
                How::Positions(at) => {
                    for record in &list {
                        self.seek(record, at[i] * record.span()).await?;
                    }
                    format!(
                        "{}% {}",
                        (at[i] * 1000.0).round() / 10.0,
                        describe::ms((at[i] * longest).round())
                    )
                }
                How::Steps { every, .. } => {
                    if let Some(clock) = clock
                        && i > 0
                    {
                        clock.step(*every).await?;
                    }
                    let now = every.as_millis() as f64 * i as f64;
                    for record in &list {
                        self.seek(record, now.min(record.span())).await?;
                    }
                    describe::ms(now)
                }
            };
            self.two_frames().await;
            let shot = self.screenshot(&options).await?;
            done.labels.push(label.clone());
            tiles.push(Tile {
                label,
                width: self.viewport().width,
                jpeg: shot.jpeg,
            });
        }
        let separate = o.separate;
        done.pictures = picture::aside(move || {
            if separate {
                tiles.chunks(1).map(sheet).collect()
            } else {
                Ok(vec![sheet(&tiles)?])
            }
        })
        .await?;
        Ok(done)
    }

    /// Stops the page's timeline and collects what begins on it.
    async fn pause_animations(&self) -> Result<(Records, Undo)> {
        #[derive(Deserialize)]
        struct Started {
            animation: Record,
        }
        #[derive(Deserialize)]
        struct Canceled {
            id: String,
        }
        let records: Records = Arc::default();
        let (new, gone) = (records.clone(), records.clone());
        // Handlers first: an event without one is dropped.
        let handlers = [
            self.session().on("Animation.animationStarted", move |e| {
                if let Some(started) = e.read::<Started>() {
                    let mut records = new.lock();
                    if !records.iter().any(|r| r.id == started.animation.id) {
                        records.push(started.animation);
                    }
                }
            }),
            self.session().on("Animation.animationCanceled", move |e| {
                if let Some(canceled) = e.read::<Canceled>() {
                    gone.lock().retain(|r| r.id != canceled.id);
                }
            }),
        ];
        let page = self.clone();
        let undo = Undo::new(async move {
            drop(handlers);
            let session = page.session();
            let _ = session
                .tell("Animation.setPlaybackRate", json!({"playbackRate": 1}))
                .await;
            let _ = session.tell("Animation.disable", ()).await;
        });
        self.session().tell("Animation.enable", ()).await?;
        self.session()
            .tell("Animation.setPlaybackRate", json!({"playbackRate": 0}))
            .await?;
        Ok((records, undo))
    }

    async fn seek(&self, record: &Record, to: f64) -> Result<()> {
        self.session()
            .tell(
                "Animation.seekAnimations",
                json!({"animations": [record.id], "currentTime": to}),
            )
            .await?;
        Ok(())
    }

    /// Waits until the page drew twice, or a moment: what was changed is on the screen then.
    async fn two_frames(&self) {
        const FRAMES: &str =
            "new Promise(r => requestAnimationFrame(() => requestAnimationFrame(() => r(1))))";
        let world = self.world("frames");
        let drawn = world.eval::<serde_json::Value>(self.session(), "", FRAMES);
        let _ = tokio::time::timeout(Duration::from_secs(1), drawn).await;
    }
}
