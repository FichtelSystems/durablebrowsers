//! Pages over time: an animation picture by picture, and a watch that goes on while the agent does something
//! else.

use std::sync::Arc;
use std::time::{Duration, Instant};

use host::{Caller, Turn};
use page::{
    Animate, Error, How, Kind, MediaPoint, WatchLog, WatchOptions, WatchState, clean, seconds,
};
use parking_lot::Mutex;
use serde::Deserialize;
use serde_json::{Value, json};
use tokio::time::timeout;

use crate::call::{On, Said, head, stepped};
use crate::tool::{Tool, free, on_page};
use crate::{Answer, Result, Tools};

pub(crate) const TOOLS: &[Tool] = &[
    Tool {
        name: "browser_animation",
        title: "Pictures of an animation",
        description: "Click or hover a ref and picture its animations at exact positions; for motion that scripts draw, step the \
            page's clock with every and frames.",
        schema: r#"{"type": "object", "properties": {
            "ref": {"type": "string", "description": "Without it: what runs already."},
            "do": {"enum": ["click", "hover"]},
            "positions": {"type": "array", "maxItems": 8, "items": {"type": "number"}, "description": "0 to 1."},
            "every": {"type": "integer", "description": "Milliseconds."},
            "frames": {"type": "integer", "description": "At most 8."},
            "separate": {"type": "boolean", "description": "Not in one strip."},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(animation),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_watch",
        title: "Watch a page over time",
        description: "Pictures of the page or a ref every few seconds, or at points of a video, in one sheet: until a text comes or \
            goes, the media ended, or limit. Over 10 s it answers its id at once; {id} reads it. The browser is busy meanwhile.",
        schema: r#"{"type": "object", "properties": {
            "id": {"type": "string", "description": "Read a watch; with stop end it, with frame see one picture."},
            "ref": {"type": "string"},
            "every": {"type": "number", "description": "Seconds."},
            "at": {"type": "array", "maxItems": 24, "items": {"type": ["number", "string"]}, "description": "Media times: seconds or \"25%\"."},
            "media": {"type": "string", "description": "Ref of a video or audio."},
            "ended": {"type": "boolean", "description": "Until the media ended."},
            "play": {"type": "boolean"},
            "rate": {"type": "number"},
            "text": {"type": "string", "description": "Until it appears."},
            "gone": {"type": "string", "description": "Until it is gone."},
            "address": {"type": "string", "description": "Until the address has it."},
            "limit": {"type": "number", "maximum": 1800, "description": "Seconds."},
            "stop": {"type": "boolean"},
            "frame": {"type": "integer"},
            {session}}}"#,
        run: free!(watch),
        ..Tool::PLAIN
    },
];

/// What a watch does in its browser's turn.
static FOLLOW: Tool = Tool {
    name: "browser_watch",
    run: on_page!(follow),
    ..Tool::PLAIN
};

fn wrong(text: impl Into<String>) -> Error {
    Error::new(Kind::Argument, text)
}

#[derive(Deserialize)]
#[serde(default)]
#[derive(Default)]
struct Animation {
    r#ref: Option<String>,
    r#do: String,
    positions: Vec<f64>,
    every: Option<u64>,
    frames: Option<usize>,
    separate: bool,
}

async fn animation(on: &On<'_>, a: Animation) -> Result<Said> {
    let stepped = a.every.is_some() || a.frames.is_some();
    if stepped && !a.positions.is_empty() {
        return Err(wrong(
            "`positions` are of the page's animations, `every` and `frames` steps of its clock: give one of them.",
        ));
    }
    let how = if stepped {
        How::Steps {
            every: Duration::from_millis(a.every.unwrap_or(0)),
            frames: a.frames.unwrap_or(8),
        }
    } else {
        How::Positions(a.positions)
    };
    let seen = on
        .page
        .animate(&Animate {
            r: a.r#ref.as_deref(),
            act: &a.r#do,
            how,
            separate: a.separate,
        })
        .await?;
    let did = match &seen.acted {
        Some(what) if a.r#do == "hover" => format!("after hovering {what}"),
        Some(what) => format!("after clicking {what}"),
        None => "running already".to_string(),
    };
    let mut body = match (seen.animations.len(), seen.stepped) {
        (0, false) => {
            return Ok(Said::note(format!(
                "no animation started {did}: motion that a script draws is none; step the page's clock with every \
                 and frames"
            )));
        }
        (0, true) => {
            format!("no animation on the timeline {did}; the pictures step the page's clock\n")
        }
        (1, _) => format!("1 animation {did}:\n"),
        (n, _) => format!("{n} animations {did}:\n"),
    };
    for one in &seen.animations {
        body += &format!("- {one}\n");
    }
    if seen.more > 0 {
        body += &format!("({} more were not followed)\n", seen.more);
    }
    let shape = match a.separate {
        true => format!("{} pictures", seen.labels.len()),
        false => format!("one picture of {} side by side", seen.labels.len()),
    };
    body += &format!("({shape}: {})\n", seen.labels.join(", "));
    if seen.lifted {
        body += "(motion is off here: it was let for this call)\n";
    }
    Ok(Said {
        body,
        pictures: seen.pictures,
        ..Said::default()
    })
}

/// How long a call waits for a watch.
const WAIT: Duration = Duration::from_secs(10);
/// How long a watch can be read after its end, and how many of them.
const KEPT: Duration = Duration::from_secs(30 * 60);
const MOST: usize = 16;

#[derive(Default)]
pub(crate) struct Watches(Mutex<Vec<Arc<Watch>>>);

struct Watch {
    id: String,
    session: String,
    /// The run of the client whose current browser it holds; `None` when it was told which one.
    run: Option<String>,
    options: WatchOptions,
    log: WatchLog,
    now: Mutex<Now>,
}

#[derive(Default)]
struct Now {
    /// The first line of its answers: its browser, and what that shows.
    head: String,
    ended: Option<Instant>,
}

impl Watches {
    fn add(&self, watch: Watch) -> Arc<Watch> {
        let mut all = self.0.lock();
        all.retain(|w| w.now.lock().ended.is_none_or(|at| at.elapsed() < KEPT));
        if all.len() >= MOST
            && let Some(old) = all.iter().position(|w| w.now.lock().ended.is_some())
        {
            all.remove(old);
        }
        let watch = Arc::new(watch);
        all.push(watch.clone());
        watch
    }

    /// Ends the watch that holds the browser a call is about to need, and says so.
    pub(crate) fn make_way(&self, caller: &Caller, session: Option<&str>) -> Option<String> {
        let run = &caller.holder.instance;
        let all = self.0.lock();
        let held = all.iter().find(|w| {
            let same = match session {
                Some(id) => w.session == id,
                None => w.run.as_ref().is_some_and(|r| r == run),
            };
            same && w.now.lock().ended.is_none()
        })?;
        held.log.stop();
        Some(format!(
            "watch {} ended for this call: browser_watch {{\"id\": \"{}\"}} shows what it saw",
            held.id, held.id
        ))
    }

    fn find(&self, id: &str) -> Option<Arc<Watch>> {
        self.0.lock().iter().find(|w| w.id == id).cloned()
    }

    fn forget(&self, watch: &Arc<Watch>) {
        self.0.lock().retain(|w| !Arc::ptr_eq(w, watch));
    }
}

#[derive(Deserialize)]
#[serde(default)]
#[derive(Default)]
struct WatchArgs {
    id: Option<String>,
    session: Option<String>,
    r#ref: Option<String>,
    every: Option<f64>,
    at: Vec<Value>,
    media: Option<String>,
    ended: bool,
    play: bool,
    rate: Option<f64>,
    text: Option<String>,
    gone: Option<String>,
    address: Option<String>,
    limit: Option<f64>,
    stop: bool,
    frame: Option<usize>,
}

async fn watch(tools: &Tools, caller: &Caller, a: WatchArgs) -> Result<Answer> {
    let watches = &tools.0.watches;
    if let Some(id) = &a.id {
        let Some(watch) = watches.find(id) else {
            return Err(Error::new(
                Kind::NotFound,
                format!(
                    "There is no watch {}: one can be read for {} minutes after its end.",
                    clean(id, 20),
                    KEPT.as_secs() / 60
                ),
            ));
        };
        return watch.read(a.stop, a.frame).await;
    }
    if a.stop || a.frame.is_some() {
        return Err(wrong(
            "`stop` and `frame` are for a watch that runs or ran: give its `id`.",
        ));
    }
    let time = |name: &str, s: Option<f64>| match s {
        Some(s) if !(s > 0.0 && s < 1e6) => Err(wrong(format!("`{name}` is in seconds, above 0."))),
        s => Ok(s.map(Duration::from_secs_f64)),
    };
    let options = WatchOptions {
        r: a.r#ref,
        media: a.media,
        every: time("every", a.every)?,
        at: a.at.iter().map(point).collect::<Result<_>>()?,
        ended: a.ended,
        text: a.text,
        gone: a.gone,
        address: a.address,
        limit: time("limit", a.limit)?,
        play: a.play,
        rate: a.rate,
    };
    options.check()?;
    let ended = watches.make_way(caller, a.session.as_deref());
    let mut turn = tools
        .host()
        .turn(caller, a.session.as_deref(), true)
        .await?;
    let mut notes = std::mem::take(&mut turn.notes);
    notes.extend(ended);
    let run_of = caller.holder.instance.clone();
    let watch = watches.add(Watch {
        id: store::new_id("w_", 4),
        session: turn.id().to_string(),
        run: a.session.is_none().then_some(run_of),
        options,
        log: WatchLog::default(),
        now: Mutex::new(Now {
            head: head(&turn, &turn.page(), String::new(), notes).await,
            ended: None,
        }),
    });
    tokio::spawn(run(tools.clone(), caller.clone(), turn, watch.clone()));
    watch.log.begun().await;
    let state = watch.log.state();
    if !state.started {
        // It never was one: its call says why.
        watches.forget(&watch);
        let why = state.ended.unwrap_or_default();
        return Err(Error::new(Kind::Browser, why));
    }
    if state.limit <= WAIT {
        let _ = timeout(state.limit + WAIT, watch.log.over()).await;
    }
    Ok(watch.said().await)
}

/// Has the browser's turn for as long as it watches.
async fn run(tools: Tools, caller: Caller, turn: Turn, watch: Arc<Watch>) {
    let on = On {
        tools: &tools,
        caller: &caller,
        turn: &turn,
        page: turn.page(),
        step: true,
    };
    let done = stepped(&on, &FOLLOW, json!({"id": watch.id})).await;
    watch.log.end(&match done {
        Ok(_) => "ended".to_string(),
        Err(e) => e.text,
    });
    let now = if turn.is_lost() {
        None
    } else {
        Some(head(&turn, &turn.page(), String::new(), Vec::new()).await)
    };
    let mut state = watch.now.lock();
    state.ended = Some(Instant::now());
    if let Some(now) = now {
        state.head = now;
    }
}

#[derive(Deserialize)]
struct Follow {
    id: String,
}

async fn follow(on: &On<'_>, a: Follow) -> Result<Said> {
    let Some(watch) = on.tools.0.watches.find(&a.id) else {
        return Err(wrong("The watch is gone."));
    };
    on.page.follow(&watch.options, &watch.log).await?;
    Ok(Said::default())
}

fn point(value: &Value) -> Result<MediaPoint> {
    let text = value.as_str().map(str::trim);
    let percent = text.and_then(|t| t.strip_suffix('%'));
    let read = match (value.as_f64(), text, percent) {
        (Some(s), ..) => Some(MediaPoint::Seconds(s)),
        (_, _, Some(p)) => p.trim().parse().ok().map(MediaPoint::Percent),
        (_, Some(s), _) => s.parse().ok().map(MediaPoint::Seconds),
        _ => None,
    };
    read.ok_or_else(|| wrong("A point of `at` is seconds (12.5) or a part of the media (\"25%\")."))
}

impl Watch {
    async fn read(&self, stop: bool, frame: Option<usize>) -> Result<Answer> {
        if let Some(n) = frame {
            let count = self.log.state().frames;
            let Some(picture) = n.checked_sub(1).and_then(|n| self.log.frame(n)) else {
                return Err(wrong(format!(
                    "Watch {} has {count} pictures: `frame` is 1 to {count}.",
                    self.id
                )));
            };
            return Ok(Answer {
                text: format!(
                    "watch {} · picture {n} of {count}, at {}\n",
                    self.id,
                    picture.label()
                ),
                pictures: vec![picture.jpeg.to_vec()],
                failed: false,
            });
        }
        if stop {
            self.log.stop();
        }
        let _ = timeout(WAIT, self.log.over()).await;
        Ok(self.said().await)
    }

    async fn said(&self) -> Answer {
        let state = self.log.state();
        let mut text = self.now.lock().head.clone();
        text += &self.told(&state);
        let mut pictures = Vec::new();
        if state.ended.is_some() {
            match self.log.sheet().await {
                Ok(Some(sheet)) => {
                    text += &format!(
                        "(one picture of all, each under its time; browser_watch {{\"id\": \"{}\", \"frame\": n}} shows \
                         one)\n",
                        self.id
                    );
                    pictures.push(sheet);
                }
                Ok(None) => {}
                Err(e) => text += &format!("(no sheet: {e})\n"),
            }
        } else {
            text += &format!(
                "(browser_watch {{\"id\": \"{}\"}} waits up to {} s for its end, another call on {} ends it)\n",
                self.id,
                WAIT.as_secs(),
                self.session
            );
        }
        Answer {
            text,
            pictures,
            failed: false,
        }
    }

    fn told(&self, state: &WatchState) -> String {
        let (id, elapsed) = (&self.id, seconds(state.elapsed));
        let mut out = match &state.ended {
            Some(why) => format!("watch {id} ended after {elapsed}: {why}\n"),
            None => format!(
                "watch {id} runs: {elapsed} of at most {}\n",
                seconds(state.limit)
            ),
        };
        if let Some(media) = &state.media {
            out += &format!("media: {media}\n");
        }
        out += &format!("{} pictures", state.frames);
        match state.every {
            None => out += ", at the points of `at`",
            Some(every) => {
                out += &format!(", every {}", seconds(every));
                if state.every_media {
                    out += " of the media's time";
                }
            }
        }
        if state.thinned {
            out += " (every second one was dropped to keep them few)";
        }
        out.push('\n');
        if !state.moments.is_empty() {
            let all: Vec<_> = state.moments.iter().map(ToString::to_string).collect();
            out += &format!("most change: {}\n", all.join(", "));
        } else if state.ended.is_some() && state.frames > 1 {
            out += "no picture changed much from the one before\n";
        }
        for note in &state.notes {
            out += &format!("({note})\n");
        }
        out
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_point_is_seconds_or_a_part() {
        for (value, is) in [
            (json!(12.5), MediaPoint::Seconds(12.5)),
            (json!("3"), MediaPoint::Seconds(3.0)),
            (json!(" 25 %"), MediaPoint::Percent(25.0)),
        ] {
            assert_eq!(point(&value).unwrap(), is);
        }
        for wrong in [json!("soon"), json!(true), json!("%")] {
            assert!(point(&wrong).is_err(), "{wrong}");
        }
    }
}
