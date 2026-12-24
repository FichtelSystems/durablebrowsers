//! Starts browsers and repairs a start that fails: looks at the cause, then takes the steps that can help
//! it, one after the other, within the time the caller has.

mod steps;

use std::path::{Path, PathBuf};
use std::time::Duration;

use parking_lot::Mutex;
use tokio::time::{Instant, sleep};

use crate::browser::{Browser, Options, StartError};
use crate::find::{self, Installed};
use crate::{folder, sys};
use steps::{Step, Steps};

/// Less than this is no time to start a browser in.
const LEAST: Duration = Duration::from_millis(500);

pub enum Kind {
    /// A profile's folder, which is never thrown away.
    Profile(PathBuf),
    /// A shared browser's folder: a broken one is made new, under another name when it cannot be removed.
    /// [`Browser::folder`] says which it became.
    Shared(PathBuf),
}

pub struct Started {
    pub browser: Browser,
    /// One line, when the first try failed: what was wrong and what helped.
    pub repaired: Option<String>,
}

/// Why no browser starts.
#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Cause {
    /// This computer has none.
    NoBrowser,
    /// The system does not run the program, with its reason.
    Program(String),
    /// The folder cannot be made or read, with the system's reason.
    Folder(String),
    /// Somebody holds the folder.
    Held(String),
    /// An update of the browser is being swapped in.
    Update,
    /// It ends before it answers, with its exit status.
    Ended(String),
    /// It runs and does not answer.
    Silent,
}

/// No way of starting a browser worked. Its text is what an agent reads.
#[derive(Debug)]
pub struct Broken {
    pub cause: Cause,
    /// Each try, in order: how, and how it failed.
    pub tried: Vec<String>,
    /// The end of what the last browser that wrote anything wrote.
    pub said: String,
}

impl std::error::Error for Broken {}

impl std::fmt::Display for Broken {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        const DOCTOR: &str = "`durablebrowsers doctor`";
        match &self.cause {
            Cause::NoBrowser => write!(
                f,
                "This computer has no Chrome and no Chromium. Install one, or name one as `chrome` in \
                 config.toml, then call again; {DOCTOR} shows where it is looked for."
            ),
            Cause::Program(why) => write!(
                f,
                "The browser cannot be started: {why}. {DOCTOR} shows the program; install Chrome again \
                 or name another as `chrome` in config.toml, then call again."
            ),
            Cause::Folder(why) => write!(
                f,
                "The browser's folder cannot be used: {why}. Make room or give back the right to write \
                 there, then call again; {DOCTOR} shows the folder."
            ),
            Cause::Held(who) => write!(
                f,
                "This profile's folder is held by {who}. Call again when that has ended, or open a \
                 session without this profile; {DOCTOR} shows the process."
            ),
            Cause::Update => write!(
                f,
                "The browser is being updated and does not start until that is done. Call again in a \
                 minute; if it stays so, {DOCTOR} says why."
            ),
            Cause::Ended(status) => write!(
                f,
                "The browser ends as soon as it starts ({status}), in {} tries. Run {DOCTOR}, which shows \
                 what it writes, then call again.",
                self.tried.len()
            ),
            Cause::Silent => write!(
                f,
                "The browser starts but does not answer, in {} tries. Call again when the computer has \
                 less to do; if it stays so, run {DOCTOR}.",
                self.tried.len()
            ),
        }
    }
}

/// Starts browsers, and keeps in mind what helped the last time.
pub struct Launcher {
    data: PathBuf,
    chosen: Option<PathBuf>,
    /// The only programs it knows, instead of what is installed.
    among: Option<Vec<PathBuf>>,
    extra: Vec<String>,
    kept: Mutex<Option<Kept>>,
}

/// A way that worked when the usual one did not. It holds until one of the browsers is another version.
struct Kept {
    installed: Vec<Installed>,
    program: PathBuf,
    plain: bool,
}

impl Launcher {
    /// `data` is the folder that all profile folders lie in, `chosen` a program to try before all others.
    pub fn new(data: PathBuf, chosen: Option<PathBuf>) -> Launcher {
        Launcher {
            data,
            chosen,
            among: None,
            extra: Vec::new(),
            kept: Mutex::new(None),
        }
    }

    /// Switches that every start gets as well.
    pub fn with_extra(mut self, extra: Vec<String>) -> Launcher {
        self.extra = extra;
        self
    }

    /// Tries these programs only, for a test that starts something else in Chrome's place.
    #[doc(hidden)]
    pub fn among(mut self, programs: Vec<PathBuf>) -> Launcher {
        self.among = Some(programs);
        self
    }

    /// Not on the caller's thread: a program may be asked for its version.
    async fn installed(&self) -> Vec<Installed> {
        let (among, chosen) = (self.among.clone(), self.chosen.clone());
        let looked = tokio::task::spawn_blocking(move || match among {
            Some(programs) => find::look_at(programs),
            None => find::find(chosen.as_deref()),
        });
        looked.await.unwrap_or_default()
    }

    /// Starts a browser on the folder, which lies inside the data folder.
    pub async fn start(&self, kind: Kind, limit: Duration) -> Result<Started, Broken> {
        self.start_with(kind, limit, &[]).await
    }

    /// [`start`](Launcher::start) with switches for this browser alone.
    pub async fn start_with(
        &self,
        kind: Kind,
        limit: Duration,
        switches: &[String],
    ) -> Result<Started, Broken> {
        let until = Instant::now() + limit;
        let (mut folder, shared) = match kind {
            Kind::Profile(folder) => (folder, false),
            Kind::Shared(folder) => (folder, true),
        };
        let mut broken = Broken {
            cause: Cause::NoBrowser,
            tried: Vec::new(),
            said: String::new(),
        };
        folder = match folder::inside(&self.data, &folder) {
            Ok(folder) => folder,
            Err(e) => {
                broken.cause = Cause::Folder(e.to_string());
                return Err(broken);
            }
        };
        let usual = self.installed().await;
        let mut browsers = usual.clone();
        if !shared {
            // The first stays in any case: its error says more than none.
            let mut first = true;
            browsers.retain(|b| std::mem::take(&mut first) || find::can_open(b, &folder));
        }
        let mut plain = false;
        {
            let mut kept = self.kept.lock();
            match &*kept {
                Some(way) if way.installed == usual => {
                    if let Some(at) = browsers.iter().position(|b| b.path == way.program) {
                        browsers[..=at].rotate_right(1);
                        plain = way.plain;
                    }
                }
                _ => *kept = None,
            }
        }

        let mut steps = Steps::new(shared, plain, browsers.len());
        let mut browsers = browsers.into_iter();
        let Some(mut browser) = browsers.next() else {
            return Err(broken);
        };
        let mut how = String::new();
        loop {
            let left = until.saturating_duration_since(Instant::now());
            if left < LEAST {
                return Err(self.give_up(broken));
            }
            let options = Options {
                program: browser.path.clone(),
                folder: folder.clone(),
                plain,
                extra: [switches, &self.extra].concat(),
            };
            let error = match Browser::start(&options, steps.share(limit, left)).await {
                Ok(started) => {
                    let repaired = broken.tried.first().map(|first| {
                        let line = format!("{first}; it started {how}");
                        tracing::warn!("a browser was repaired: {line}");
                        line
                    });
                    if browser.path != usual[0].path || plain {
                        *self.kept.lock() = Some(Kept {
                            installed: usual,
                            program: browser.path,
                            plain,
                        });
                    }
                    return Ok(Started {
                        browser: started,
                        repaired,
                    });
                }
                Err(error) => error,
            };
            // What helped the last time does not any more.
            *self.kept.lock() = None;
            let named = match &browser.version {
                Some(version) => format!("{} {version}", browser.name),
                None => browser.name.to_string(),
            };
            let with = if how.is_empty() {
                String::new()
            } else {
                format!(", {how}")
            };
            broken.tried.push(format!("{named}{with}: {error}"));
            if !error.said().is_empty() {
                broken.said = error.said().to_string();
            }
            let path = browser.path.clone();
            let looked = tokio::task::spawn_blocking(move || Installed::at(&path));
            let now = looked.await.unwrap_or_default();
            let updating = browser.pending || now.as_ref() != Some(&browser);
            let cause = cause_of(&error);
            // An update that is swapped in ends the first start; what fails after that is something else.
            let as_update = updating && steps.may_be_update(&cause);
            broken.cause = if as_update { Cause::Update } else { cause };
            if !matches!(error, StartError::Held(_)) {
                // Nobody held the folder before this start, so what does now is its own.
                self.end_leftovers(&folder).await;
            }

            how = loop {
                let left = until.saturating_duration_since(Instant::now());
                let Some(step) = steps.next(&broken.cause) else {
                    return Err(self.give_up(broken));
                };
                match step {
                    Step::Again => {
                        sleep(Duration::from_millis(if as_update { 700 } else { 300 })).await;
                        if let Some(now) = now {
                            browser = now;
                        }
                        let stale = folder::busy(&folder).is_ok_and(|who| who.is_none())
                            && sys::unlock(&folder);
                        break if stale {
                            "after a lock of another computer was removed".to_string()
                        } else {
                            "on another try".to_string()
                        };
                    }
                    Step::Free => {
                        // Time for the start itself stays.
                        let limit = if shared {
                            left.min(Duration::from_secs(1))
                        } else {
                            left.saturating_sub((limit / 4).max(LEAST))
                        };
                        match self.free(&folder, limit).await {
                            Ok(ended) => {
                                break format!(
                                    "after {ended} leftover processes on its folder were ended"
                                );
                            }
                            // Another step may do without the folder.
                            Err(who) => {
                                steps.not_free();
                                broken.cause = Cause::Held(who);
                            }
                        }
                    }
                    Step::Fresh => match fresh(&folder).await {
                        Ok(new) => {
                            folder = new;
                            break "on a fresh folder".to_string();
                        }
                        Err(e) => broken.cause = Cause::Folder(e.to_string()),
                    },
                    Step::Plain => {
                        plain = true;
                        break "with fewer switches".to_string();
                    }
                    Step::Next => {
                        // `steps` counts them.
                        let Some(next) = browsers.next() else {
                            return Err(self.give_up(broken));
                        };
                        plain = false;
                        browser = next;
                        break format!("as {}", browser.path.display());
                    }
                }
            };
        }
    }

    fn give_up(&self, broken: Broken) -> Broken {
        tracing::warn!(tried = ?broken.tried, said = broken.said, "no browser starts");
        broken
    }

    async fn end_leftovers(&self, folder: &Path) -> usize {
        let (data, folder) = (self.data.clone(), folder.to_path_buf());
        let ended = tokio::task::spawn_blocking(move || folder::end_holders(&data, &folder)).await;
        match ended {
            Ok(Ok(ended)) => ended,
            Ok(Err(e)) => {
                tracing::warn!("leftover processes could not be ended: {e}");
                0
            }
            Err(_) => 0,
        }
    }

    /// Ends our leftovers on the folder until nobody holds it. Says how many, or who still does.
    async fn free(&self, folder: &Path, limit: Duration) -> Result<usize, String> {
        let until = Instant::now() + limit;
        let mut ended = 0;
        loop {
            ended += self.end_leftovers(folder).await;
            let over = Instant::now() >= until;
            match folder::wait_free(folder, Duration::from_millis(500)).await {
                Ok(None) => return Ok(ended),
                Ok(Some(busy)) if over || busy.stays => return Err(busy.who),
                Err(e) if over => return Err(e.to_string()),
                _ => {}
            }
        }
    }
}

fn cause_of(error: &StartError) -> Cause {
    match error {
        StartError::Program(e) => Cause::Program(e.to_string()),
        StartError::Folder(e) => Cause::Folder(e.to_string()),
        StartError::Held(who) => Cause::Held(who.clone()),
        StartError::Ended { status, .. } => Cause::Ended(status.to_string()),
        StartError::Silent { .. } => Cause::Silent,
    }
}

/// An empty folder in place of a shared browser's: the same one, or one beside it while somebody has it.
async fn fresh(folder: &Path) -> std::io::Result<PathBuf> {
    let until = Instant::now() + Duration::from_secs(1);
    loop {
        let looked = folder.to_path_buf();
        let removed = tokio::task::spawn_blocking(move || {
            // On Linux a folder that is in use can be removed all the same.
            if let Some(busy) = folder::busy(&looked)? {
                return Err(std::io::Error::other(busy.who));
            }
            match std::fs::symlink_metadata(&looked) {
                Ok(is) if is.is_dir() => std::fs::remove_dir_all(&looked),
                Ok(_) => std::fs::remove_file(&looked),
                Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(()),
                Err(e) => Err(e),
            }
        })
        .await
        .map_err(std::io::Error::other)?;
        if removed.is_ok() {
            return Ok(folder.to_path_buf());
        }
        if Instant::now() >= until {
            break;
        }
        sleep(Duration::from_millis(100)).await;
    }
    let name = folder.file_name().unwrap_or_default().to_string_lossy();
    (2..1000)
        .map(|n| folder.with_file_name(format!("{name}-{n}")))
        .find(|beside| std::fs::symlink_metadata(beside).is_err())
        .ok_or_else(|| std::io::Error::other("no name is left for a fresh folder"))
}
