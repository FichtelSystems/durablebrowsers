//! A page followed over time instead of acted on: small pictures as time or a video goes by, until something
//! happens.

use std::time::Duration;

use tokio::time::{Instant, MissedTickBehavior};

use crate::error::fail;
use crate::undo::Undo;
use crate::{Kind, Page, Result, bare, picture};

mod log;
mod media;
mod shot;

use log::{Grey, grey};
pub use log::{WatchFrame, WatchLog, WatchMedia, WatchMoment, WatchState, media_clock, seconds};
use media::{Media, Playing};

const MAX_LIMIT: Duration = Duration::from_secs(30 * 60);
const LIMIT: Duration = Duration::from_secs(60);
/// The shortest time between two pictures.
const MIN_EVERY: Duration = Duration::from_millis(250);
/// The pictures of a watch that is not told how often.
const PICTURES: u32 = 12;
const MAX_POINTS: usize = 24;
const RATES: std::ops::RangeInclusive<f64> = 0.25..=16.0;
/// The most characters of a text or an address to wait for.
const MAX_TEXT: usize = 1000;
/// The time between two looks.
const PAUSE: Duration = Duration::from_millis(if cfg!(test) { 5 } else { 250 });

/// A point of a video's time.
#[derive(Clone, Copy, Debug, PartialEq)]
pub enum MediaPoint {
    Seconds(f64),
    Percent(f64),
}

/// What is watched, and until when.
#[derive(Clone, Debug, Default)]
pub struct WatchOptions {
    /// The element to picture, else the view.
    pub r: Option<String>,
    /// The ref of a video or audio, else the page's first when one is needed.
    pub media: Option<String>,
    /// Between two pictures; of the media's time when one is watched.
    pub every: Option<Duration>,
    /// Pictures at these points of the media's time instead.
    pub at: Vec<MediaPoint>,
    /// Until the media ended.
    pub ended: bool,
    /// Until this text appears.
    pub text: Option<String>,
    /// Until this text is gone.
    pub gone: Option<String>,
    /// Until the address has this; `*` is any run of characters.
    pub address: Option<String>,
    /// Else a minute, or what is left of the media.
    pub limit: Option<Duration>,
    /// Starts the media.
    pub play: bool,
    /// The media's speed while it is watched.
    pub rate: Option<f64>,
}

impl WatchOptions {
    fn watches_media(&self) -> bool {
        self.media.is_some()
            || self.ended
            || !self.at.is_empty()
            || self.play
            || self.rate.is_some()
    }

    /// Whether they fit together.
    pub fn check(&self) -> Result<()> {
        if self.limit.is_some_and(|l| l.is_zero() || l > MAX_LIMIT) {
            fail!(
                Argument,
                "limit is in seconds, up to {}",
                MAX_LIMIT.as_secs()
            );
        }
        if self.every.is_some_and(|e| e < MIN_EVERY) {
            fail!(
                Argument,
                "every is in seconds, at least {}",
                MIN_EVERY.as_secs_f64()
            );
        }
        if self.every.is_some() && !self.at.is_empty() {
            fail!(
                Argument,
                "every and at are two ways to choose pictures: give one"
            );
        }
        if self.at.len() > MAX_POINTS {
            fail!(Argument, "at most {MAX_POINTS} points in at");
        }
        if self.rate.is_some_and(|r| !RATES.contains(&r)) {
            fail!(Argument, "rate is {} to {}", RATES.start(), RATES.end());
        }
        let texts = [&self.text, &self.gone, &self.address];
        if texts.into_iter().flatten().any(|t| t.len() > MAX_TEXT) {
            fail!(
                Argument,
                "a text or an address to watch for is at most {MAX_TEXT} characters"
            );
        }
        let sound = |at: &MediaPoint| match at {
            MediaPoint::Seconds(s) => *s >= 0.0 && s.is_finite(),
            MediaPoint::Percent(p) => (0.0..=100.0).contains(p),
        };
        if !self.at.iter().all(sound) {
            fail!(
                Argument,
                "a point of at is seconds from 0, or a percent from 0% to 100%"
            );
        }
        Ok(())
    }
}

/// When the next picture is due.
enum Pace {
    /// Points of the media's time that are still to come.
    Points(std::collections::VecDeque<f64>),
    /// The media's time.
    Media(f64),
    Wall(Duration),
}

/// One watch under way.
struct Watch<'a> {
    page: &'a Page,
    o: &'a WatchOptions,
    log: &'a WatchLog,
    start: Instant,
    limit: Duration,
    media: Option<(Media, Playing)>,
    last: Option<Grey>,
    /// It was said that the element is not in the view.
    boxless: bool,
}

impl Page {
    /// Watches the page until something of `o` happens, its limit passed or the log is told to stop, and
    /// writes what it sees into `log`. Given up by its caller it leaves the log open: [`WatchLog::end`].
    pub async fn follow(&self, o: &WatchOptions, log: &WatchLog) -> Result<()> {
        o.check()?;
        self.may_picture()?;
        if let Some(r) = &o.r {
            self.element(r)?;
        }
        let (mut media, mut points) = (None, Vec::new());
        let mut limit = o.limit;
        let mut every = o.every;
        let mut back = None;
        if o.watches_media() {
            let found = self.find_media(o.media.as_deref()).await?;
            let mut now = found.read().await?;
            let before = now.rate;
            if o.play || o.rate.is_some() {
                now = found.set(o.play, o.rate).await?;
            }
            if o.rate.is_some_and(|rate| rate != before) && before > 0.0 {
                let media = found.clone();
                let undo = Undo::new(async move {
                    let _ = media.set(false, Some(before)).await;
                });
                back = Some((undo, before));
            }
            if o.play && now.paused && !now.ended {
                log.note("the media did not start: the page or the browser refused to play it");
            }
            points = points_of(&o.at, &now)?;
            if limit.is_none() {
                limit = now.length().and_then(|length| {
                    let end = match points.last() {
                        Some(last) if !o.ended => *last,
                        _ if o.ended => length,
                        _ => return None,
                    };
                    let rate = if now.rate > 0.0 { now.rate } else { 1.0 };
                    let left = Duration::try_from_secs_f64((end - now.time) / rate);
                    Some((left.unwrap_or_default() + Duration::from_secs(10)).min(MAX_LIMIT))
                });
            }
            if (o.ended || !points.is_empty()) && now.paused && !now.ended {
                log.note(
                    "the media is paused: its time moves only when the page plays it (play: true starts it)",
                );
            }
            if every.is_none()
                && let Some(length) = now.length()
            {
                let left = Duration::try_from_secs_f64(length - now.time).unwrap_or_default();
                every = Some((left / PICTURES).max(MIN_EVERY));
            }
            media = Some((found, now));
        }
        let limit = limit.unwrap_or(LIMIT);
        let every_media = media
            .as_ref()
            .is_some_and(|(_, now)| o.every.is_some() || now.length().is_some());
        let every = every.unwrap_or((limit / PICTURES).max(MIN_EVERY));
        let pace = match &media {
            Some((_, now)) if points.is_empty() && every_media => Pace::Media(now.time),
            _ if points.is_empty() => Pace::Wall(Duration::ZERO),
            _ => Pace::Points(points.into()),
        };
        log.begin(
            limit,
            (!matches!(pace, Pace::Points(_))).then_some(every),
            matches!(pace, Pace::Media(_)),
            media.as_ref().map(|(m, now)| m.told(now, now.time)),
        );
        let watch = Watch {
            page: self,
            o,
            log,
            start: Instant::now(),
            limit,
            media,
            last: None,
            boxless: false,
        };
        let reason = watch.run(pace).await;
        if let Some((undo, before)) = back {
            undo.now().await;
            log.note(&format!("the media's rate is back at {before}x"));
        }
        log.end(&reason);
        Ok(())
    }
}

/// The points that are still ahead of the media, in seconds.
fn points_of(at: &[MediaPoint], now: &Playing) -> Result<Vec<f64>> {
    let mut points = Vec::new();
    for point in at {
        let point = match (point, now.length()) {
            (MediaPoint::Seconds(s), _) => *s,
            (MediaPoint::Percent(p), Some(length)) => length * p / 100.0,
            (MediaPoint::Percent(_), None) => fail!(
                Argument,
                "the media's duration is not known (a stream): give at in seconds"
            ),
        };
        if point >= now.time - 0.05 {
            points.push(point);
        }
    }
    if points.is_empty() && !at.is_empty() {
        fail!(
            Argument,
            "every point of at is behind the media's time ({})",
            media_clock(now.time)
        );
    }
    points.sort_by(f64::total_cmp);
    Ok(points)
}

impl Watch<'_> {
    /// Looks until it ends, and says why it did.
    async fn run(mut self, mut pace: Pace) -> String {
        let mut tick = tokio::time::interval(PAUSE);
        tick.set_missed_tick_behavior(MissedTickBehavior::Delay);
        let mut first = true;
        loop {
            tokio::select! {
                biased;
                () = self.log.stopped() => return self.finish("stopped by browser_watch").await,
                _ = tick.tick() => {}
            }
            if let Some(dialog) = self.page.dialog() {
                return format!("a dialog opened: {}", dialog.line());
            }
            if let Some((media, now)) = &mut self.media {
                match media.read().await {
                    Ok(playing) => {
                        self.log.media(&playing);
                        *now = playing;
                    }
                    Err(_) => return self.finish("the media is gone from the page").await,
                }
            }
            let due = self.due(&mut pace) || first;
            first = false;
            match self.ended(&pace).await {
                Ok(None) => {}
                Ok(Some(reason)) => return self.finish(&reason).await,
                Err(e) if e.kind == Kind::Ended => return e.text,
                Err(e) => {
                    return self
                        .finish(&format!("the page could not be read: {e}"))
                        .await;
                }
            }
            if due && let Err(e) = self.picture().await {
                if matches!(e.kind, Kind::Refused | Kind::Ended | Kind::Dialog) {
                    return e.text;
                }
                return self.finish(&format!("a picture failed: {e}")).await;
            }
        }
    }

    fn time(&self) -> f64 {
        self.media.as_ref().map_or(0.0, |(_, now)| now.time)
    }

    fn due(&self, pace: &mut Pace) -> bool {
        let time = self.time();
        let mut due = false;
        match pace {
            Pace::Points(points) => {
                while points.front().is_some_and(|p| time >= p - 0.01) {
                    points.pop_front();
                    due = true;
                }
            }
            Pace::Media(next) => {
                let step = self.log.every().as_secs_f64();
                if time < *next - 2.0 * step {
                    *next = time; // sought back, or a loop began again
                }
                while *next <= time + 0.01 {
                    *next += step;
                    due = true;
                }
            }
            Pace::Wall(next) => {
                let now = self.start.elapsed();
                while *next <= now {
                    *next += self.log.every();
                    due = true;
                }
            }
        }
        due
    }

    /// What ends the watch now.
    async fn ended(&self, pace: &Pace) -> Result<Option<String>> {
        let o = self.o;
        if o.ended && self.media.as_ref().is_some_and(|(_, now)| now.ended) {
            return Ok(Some("the media ended".into()));
        }
        if let Some(text) = &o.text
            && self.shows(text).await? == Some(true)
        {
            return Ok(Some(format!("text {text:?} appeared")));
        }
        if let Some(text) = &o.gone
            && self.shows(text).await? == Some(false)
        {
            return Ok(Some(format!("text {text:?} is gone")));
        }
        if let Some(address) = &o.address
            && has(&self.page.address_to_match().await?, &bare(address))
        {
            return Ok(Some("the address matches".into()));
        }
        let waits = o.ended || o.text.is_some() || o.gone.is_some() || o.address.is_some();
        if !waits && matches!(pace, Pace::Points(points) if points.is_empty()) {
            return Ok(Some("the media passed the last point of at".into()));
        }
        if self.start.elapsed() >= self.limit {
            return Ok(Some(format!("the time limit of {}", seconds(self.limit))));
        }
        Ok(None)
    }

    /// Whether the page has a text; `None` when it did not say in time: the next look asks again.
    async fn shows(&self, text: &str) -> Result<Option<bool>> {
        let shows = self.page.shows(text);
        match tokio::time::timeout(Duration::from_secs(5), shows).await {
            Ok(shows) => shows.map(Some),
            Err(_) => Ok(None),
        }
    }

    /// The end is always pictured: it is what the watch waited for.
    async fn finish(mut self, reason: &str) -> String {
        match self.picture().await {
            Err(e) if e.kind != Kind::Refused => format!("{reason}; the last picture failed"),
            _ => reason.into(),
        }
    }

    async fn picture(&mut self) -> Result<()> {
        let at = self.start.elapsed();
        let r = self.o.r.as_deref();
        let (jpeg, width, boxed) = self.page.watch_shot(r).await?;
        if let Some(r) = r
            && !boxed
            && !std::mem::replace(&mut self.boxless, true)
        {
            self.log.note(&format!(
                "{r} had no box in the view from {} on: the view was pictured",
                seconds(at)
            ));
        }
        let (jpeg, now) = picture::aside(move || {
            let now = grey(&jpeg)?;
            Ok((jpeg, now))
        })
        .await?;
        let change = self.last.as_ref().map(|last| now.changed(last));
        self.last = Some(now);
        let frame = WatchFrame {
            at,
            media: self.media.as_ref().map(|(_, now)| now.time),
            width,
            jpeg: jpeg.into(),
        };
        self.log.add(frame, change);
        Ok(())
    }
}

/// Whether an address has a pattern's parts in their order.
fn has(address: &str, pattern: &str) -> bool {
    let mut rest = address;
    pattern.split('*').all(|part| match rest.find(part) {
        Some(at) => {
            rest = &rest[at + part.len()..];
            true
        }
        None => false,
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_address_has_the_parts_of_a_pattern() {
        assert!(has("https://a.example/done?id=3", "/done"));
        assert!(has("https://a.example/done?id=3", "https://*/done*3"));
        assert!(!has("https://a.example/done?id=3", "id*done"));
    }

    #[test]
    fn options_that_do_not_fit_are_refused() {
        let second = Some(Duration::from_secs(1));
        for bad in [
            WatchOptions {
                every: Some(Duration::from_millis(1)),
                ..WatchOptions::default()
            },
            WatchOptions {
                every: second,
                at: vec![MediaPoint::Seconds(1.0)],
                ..WatchOptions::default()
            },
            WatchOptions {
                rate: Some(40.0),
                ..WatchOptions::default()
            },
            WatchOptions {
                limit: Some(Duration::from_secs(3600)),
                ..WatchOptions::default()
            },
            WatchOptions {
                at: vec![MediaPoint::Percent(120.0)],
                ..WatchOptions::default()
            },
        ] {
            assert!(bad.check().is_err(), "{bad:?}");
        }
    }
}
