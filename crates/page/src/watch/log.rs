//! What a watch saw so far, read while it runs and after.

use std::fmt;
use std::sync::Arc;
use std::time::Duration;

use image::RgbImage;
use image::imageops::thumbnail;
use parking_lot::Mutex;
use tokio::sync::watch;
use tokio::time::Instant;

use super::media::Playing;
use crate::sheet::{Tile, sheet};
use crate::{Result, picture};

/// The most pictures that are kept. Past it every second one goes.
const KEPT: usize = 36;

/// A picture of a watch.
#[derive(Clone, Debug)]
pub struct WatchFrame {
    /// Since the watch began.
    pub at: Duration,
    /// The media's time, when one is watched.
    pub media: Option<f64>,
    /// How wide what it shows is, in CSS pixels.
    pub width: u32,
    pub jpeg: Arc<[u8]>,
}

impl WatchFrame {
    /// Its time as the sheet shows it: the media's when there is one.
    pub fn label(&self) -> String {
        match self.media {
            Some(time) => media_clock(time),
            None => seconds(self.at),
        }
    }
}

/// A change from one picture to the next.
#[derive(Clone, Debug, PartialEq)]
pub struct WatchMoment {
    /// The labels of the two.
    pub from: String,
    pub to: String,
    /// The part of the picture that changed, in percent.
    pub change: f64,
}

impl fmt::Display for WatchMoment {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "{} to {} ({:.0}%)", self.from, self.to, self.change)
    }
}

/// The media that is watched.
#[derive(Clone, Debug, PartialEq)]
pub struct WatchMedia {
    pub name: String,
    /// Where it was when the watch began.
    pub from: f64,
    pub time: f64,
    /// Not known of a stream.
    pub duration: Option<f64>,
    pub paused: bool,
    pub ended: bool,
    pub rate: f64,
}

/// `video "Intro" [ref=e5] 0:00.0 to 0:12.0 of 0:12.0, ended`
impl fmt::Display for WatchMedia {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        let (from, to) = (media_clock(self.from), media_clock(self.time));
        write!(f, "{} {from} to {to}", self.name)?;
        if let Some(duration) = self.duration {
            write!(f, " of {}", media_clock(duration))?;
        }
        f.write_str(if self.ended {
            ", ended"
        } else if self.paused {
            ", paused"
        } else {
            ", playing"
        })?;
        if self.rate != 1.0 && self.rate > 0.0 {
            write!(f, " at {}x", self.rate)?;
        }
        Ok(())
    }
}

/// A media's time as m:ss.s
pub fn media_clock(seconds: f64) -> String {
    if !seconds.is_finite() || seconds < 0.0 {
        return "?".into();
    }
    let tenths = (seconds * 10.0).round() as u64;
    format!("{}:{:02}.{}", tenths / 600, tenths / 10 % 60, tenths % 10)
}

/// A span to a tenth of a second, below a second to a hundredth.
pub fn seconds(span: Duration) -> String {
    let s = span.as_secs_f64();
    if span < Duration::from_secs(1) && !span.as_millis().is_multiple_of(100) {
        format!("{s:.2} s")
    } else {
        format!("{s:.1} s")
    }
}

/// How a watch stands.
#[derive(Clone, Debug, Default)]
pub struct WatchState {
    pub started: bool,
    pub elapsed: Duration,
    pub limit: Duration,
    /// Between two pictures; `None` at points of the media's time.
    pub every: Option<Duration>,
    /// `every` counts the media's time.
    pub every_media: bool,
    pub frames: usize,
    /// Pictures were dropped to keep no more than a sheet shows.
    pub thinned: bool,
    pub media: Option<WatchMedia>,
    /// The most change first, at most three.
    pub moments: Vec<WatchMoment>,
    pub notes: Vec<String>,
    /// What ended it.
    pub ended: Option<String>,
}

/// The log of one watch.
#[derive(Default)]
pub struct WatchLog {
    now: Mutex<Now>,
    /// Told to stop.
    stop: watch::Sender<bool>,
    stage: watch::Sender<Stage>,
}

#[derive(Clone, Copy, Default, PartialEq, PartialOrd)]
enum Stage {
    #[default]
    Waiting,
    Begun,
    Ended,
}

#[derive(Default)]
struct Now {
    start: Option<Instant>,
    took: Duration,
    state: WatchState,
    frames: Vec<WatchFrame>,
    /// The label of the last picture, also when it was dropped.
    last: String,
    moments: Vec<WatchMoment>,
}

impl WatchLog {
    pub fn state(&self) -> WatchState {
        let now = self.now.lock();
        let mut top = now.moments.clone();
        top.retain(|m| m.change >= 1.0);
        top.sort_by(|a, b| b.change.total_cmp(&a.change));
        top.truncate(3);
        WatchState {
            started: now.start.is_some(),
            elapsed: match (&now.state.ended, now.start) {
                (None, Some(start)) => start.elapsed(),
                _ => now.took,
            },
            frames: now.frames.len(),
            moments: top,
            ..now.state.clone()
        }
    }

    /// A picture, from 0.
    pub fn frame(&self, i: usize) -> Option<WatchFrame> {
        self.now.lock().frames.get(i).cloned()
    }

    /// The pictures so far in one, each under its time; `None` when there is none.
    pub async fn sheet(&self) -> Result<Option<Vec<u8>>> {
        let frames = self.now.lock().frames.clone();
        if frames.is_empty() {
            return Ok(None);
        }
        picture::aside(move || {
            let tiles: Vec<Tile> = frames
                .iter()
                .map(|f| Tile {
                    label: f.label(),
                    width: f.width,
                    jpeg: f.jpeg.to_vec(),
                })
                .collect();
            sheet(&tiles).map(Some)
        })
        .await
    }

    /// Ends the watch with a last picture.
    pub fn stop(&self) {
        self.stop.send_replace(true);
    }

    pub(super) async fn stopped(&self) {
        // The sender is ours, so it is not gone.
        let _ = self.stop.subscribe().wait_for(|stop| *stop).await;
    }

    /// Returns when the watch began, with its limit set, or ended.
    pub async fn begun(&self) {
        let mut stage = self.stage.subscribe();
        let _ = stage.wait_for(|s| *s >= Stage::Begun).await;
    }

    /// Returns when the watch ended.
    pub async fn over(&self) {
        let mut stage = self.stage.subscribe();
        let _ = stage.wait_for(|s| *s == Stage::Ended).await;
    }

    /// Ends the log; the first reason stays.
    pub fn end(&self, reason: &str) {
        {
            let mut now = self.now.lock();
            if now.state.ended.is_some() {
                return;
            }
            now.state.ended = Some(reason.into());
            now.took = now.start.map_or(Duration::ZERO, |start| start.elapsed());
        }
        self.stage.send_replace(Stage::Ended);
    }

    pub(super) fn begin(
        &self,
        limit: Duration,
        every: Option<Duration>,
        every_media: bool,
        media: Option<WatchMedia>,
    ) {
        {
            let mut now = self.now.lock();
            now.start = Some(Instant::now());
            now.state.limit = limit;
            now.state.every = every;
            now.state.every_media = every_media;
            now.state.media = media;
        }
        self.stage.send_replace(Stage::Begun);
    }

    pub(super) fn every(&self) -> Duration {
        let every = self.now.lock().state.every;
        every.unwrap_or(super::MIN_EVERY)
    }

    pub(super) fn note(&self, note: &str) {
        self.now.lock().state.notes.push(note.into());
    }

    pub(super) fn media(&self, playing: &Playing) {
        if let Some(media) = &mut self.now.lock().state.media {
            media.time = playing.time;
            media.duration = playing.length();
            media.paused = playing.paused;
            media.ended = playing.ended;
            media.rate = playing.rate;
        }
    }

    pub(super) fn add(&self, frame: WatchFrame, change: Option<f64>) {
        let mut now = self.now.lock();
        let label = frame.label();
        let from = std::mem::replace(&mut now.last, label.clone());
        if let Some(change) = change {
            now.moments.push(WatchMoment {
                from,
                to: label,
                change,
            });
        }
        now.frames.push(frame);
        if now.frames.len() > KEPT {
            let mut i = 0;
            now.frames.retain(|_| {
                i += 1;
                i % 2 == 1
            });
            now.state.every = now.state.every.map(|every| every * 2);
            now.state.thinned = true;
        }
    }
}

/// A tiny grey copy of a picture, on which a change is measured.
pub(super) struct Grey(RgbImage);

pub(super) fn grey(jpeg: &[u8]) -> Result<Grey> {
    Ok(Grey(thumbnail(&picture::decode(jpeg)?, 32, 24)))
}

impl Grey {
    /// The part that differs, in percent.
    pub(super) fn changed(&self, from: &Grey) -> f64 {
        let level = |p: &image::Rgb<u8>| {
            let [r, g, b] = p.0.map(i32::from);
            (299 * r + 587 * g + 114 * b) / 1000
        };
        let pairs = self.0.pixels().zip(from.0.pixels());
        let moved = pairs.filter(|(a, b)| (level(a) - level(b)).abs() > 24);
        100.0 * moved.count() as f64 / f64::from(self.0.width() * self.0.height())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn past_the_most_every_second_picture_goes() {
        let log = WatchLog::default();
        let second = Duration::from_secs(1);
        log.begin(Duration::from_secs(60), Some(second), false, None);
        for i in 0..=KEPT as u32 {
            let frame = WatchFrame {
                at: second * i,
                media: None,
                width: 640,
                jpeg: Arc::default(),
            };
            log.add(frame, (i > 0).then_some(0.0));
        }
        let state = log.state();
        assert_eq!(state.frames, KEPT / 2 + 1);
        assert_eq!(state.every, Some(second * 2));
        assert!(state.thinned && state.moments.is_empty());
        assert_eq!(
            log.frame(state.frames - 1).unwrap().at,
            second * KEPT as u32
        );
    }

    #[test]
    fn times_are_short() {
        for (time, shown) in [
            (0.0, "0:00.0"),
            (8.54, "0:08.5"),
            (62.5, "1:02.5"),
            (3600.0, "60:00.0"),
            (-1.0, "?"),
        ] {
            assert_eq!(media_clock(time), shown);
        }
        assert_eq!(seconds(Duration::from_millis(250)), "0.25 s");
        assert_eq!(seconds(Duration::from_millis(600)), "0.6 s");
        assert_eq!(seconds(Duration::from_millis(12_340)), "12.3 s");
    }
}
