//! The pictures of the History: the page before and after each step. They are frames of the live picture,
//! which Chrome sends only when the page changed, so a call waits for none of them and a page that stays the
//! same costs none.

use std::collections::HashMap;
use std::path::PathBuf;
use std::sync::Arc;
use std::time::Duration;

use host::{Host, Turn};
use page::{Cast, Frame};
use parking_lot::Mutex;
use store::Store;
use tokio::time::{Instant, sleep};

/// Wide enough to read a page's text when it is shown large.
const WIDTH: u32 = 1000;

/// A page has settled when nothing changed for this long.
const QUIET: Duration = Duration::from_millis(400);
/// A page that never settles is taken as it is after this long.
const SETTLE: Duration = Duration::from_secs(3);
/// The live picture goes on for this long after the last step: the next one's picture is there then.
const LINGER: Duration = Duration::from_secs(20);

#[derive(Clone)]
pub(crate) struct Records {
    store: Arc<Store>,
    data: PathBuf,
    sessions: Arc<Mutex<HashMap<String, Arc<Recording>>>>,
}

/// The live picture of one browser of a session.
struct Recording {
    browser: u64,
    cast: Cast,
    state: Mutex<State>,
}

struct State {
    /// The frame that was stored last, and its picture's id.
    stored: Option<(u64, String)>,
    /// The step whose picture after it is still to come.
    open: Option<u32>,
    steps: u64,
}

/// A step that runs.
pub(crate) struct Record {
    recording: Arc<Recording>,
    reads: bool,
    pub(crate) before: Option<String>,
}

impl Records {
    pub(crate) fn new(host: &Host) -> Records {
        Records {
            store: host.store().clone(),
            data: host.data().to_path_buf(),
            sessions: Arc::default(),
        }
    }

    /// Before a step: its first picture, unless it only reads.
    pub(crate) fn begin(&self, turn: &Turn, reads: bool) -> Record {
        let recording = {
            let mut sessions = self.sessions.lock();
            let known = sessions
                .get(turn.id())
                .filter(|r| r.browser == turn.browser());
            match known {
                Some(recording) => recording.clone(),
                None => {
                    let recording = Arc::new(Recording {
                        browser: turn.browser(),
                        cast: turn.tabs().cast(WIDTH),
                        state: Mutex::new(State {
                            stored: None,
                            open: None,
                            steps: 0,
                        }),
                    });
                    sessions.insert(turn.id().to_string(), recording.clone());
                    recording
                }
            }
        };
        recording.state.lock().steps += 1;
        // The step before this one ends here, whether its page had settled or not.
        self.close(turn.id(), &recording);
        let before = if reads {
            None
        } else {
            self.store(turn.id(), &recording)
        };
        Record {
            recording,
            reads,
            before,
        }
    }

    /// After a step: its picture is stored once the page has settled, or when the next step begins.
    pub(crate) fn end(&self, session: &str, n: u32, record: Record) {
        let recording = record.recording;
        let steps = {
            let mut state = recording.state.lock();
            state.open = Some(n);
            state.steps
        };
        if record.reads {
            // It changed nothing: what is there now is what it read.
            self.close(session, &recording);
        }
        let records = self.clone();
        let session = session.to_string();
        tokio::spawn(async move {
            let began = Instant::now();
            loop {
                sleep(QUIET).await;
                let quiet = recording
                    .cast
                    .latest()
                    .is_none_or(|f| f.at.elapsed() >= QUIET);
                if quiet || began.elapsed() >= SETTLE {
                    break;
                }
            }
            if recording.state.lock().open == Some(n) {
                records.close(&session, &recording);
            }
            sleep(LINGER).await;
            if recording.state.lock().steps == steps {
                records.forget(&session, &recording);
            }
        });
    }

    /// Gives the open step its picture.
    fn close(&self, session: &str, recording: &Recording) {
        let Some(n) = recording.state.lock().open.take() else {
            return;
        };
        if let Some(picture) = self.store(session, recording) {
            self.store.step_after(session, n, &picture);
        }
    }

    /// The picture's id of the page as it is now; one that did not change is stored once.
    fn store(&self, session: &str, recording: &Recording) -> Option<String> {
        let frame: Frame = recording.cast.latest()?;
        let mut state = recording.state.lock();
        if let Some((n, picture)) = &state.stored
            && *n == frame.n
        {
            return Some(picture.clone());
        }
        let picture = match self.store.new_picture(session, frame.jpeg.len() as u64) {
            Ok(picture) => picture,
            Err(e) => {
                tracing::warn!(session, "a picture was not kept: {e}");
                return None;
            }
        };
        state.stored = Some((frame.n, picture.id.clone()));
        drop(state);
        let file = self.data.join(&picture.file);
        tokio::task::spawn_blocking(move || {
            let made = file.parent().map_or(Ok(()), std::fs::create_dir_all);
            if let Err(e) = made.and_then(|()| std::fs::write(&file, &frame.jpeg)) {
                tracing::warn!("a picture was not written: {e}");
            }
        });
        Some(picture.id)
    }

    fn forget(&self, session: &str, recording: &Arc<Recording>) {
        let mut sessions = self.sessions.lock();
        if sessions
            .get(session)
            .is_some_and(|r| Arc::ptr_eq(r, recording))
        {
            sessions.remove(session);
        }
    }
}
