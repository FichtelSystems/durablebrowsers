use std::io;
use std::path::{Path, PathBuf};
use std::process::ExitStatus;
use std::sync::Arc;
use std::sync::atomic::{AtomicBool, Ordering};
use std::time::Duration;

use cdp::Conn;
use parking_lot::Mutex;
use serde::Deserialize;
use serde::de::IgnoredAny;
use tokio::sync::watch;
use tokio::time::{Instant, timeout, timeout_at};

use crate::folder::{self, Claim};
use crate::said::Said;
use crate::{args, find, sys};

/// How long a killed process may take to be gone.
const DYING: Duration = Duration::from_secs(5);

#[derive(Clone, Debug)]
pub struct Options {
    pub program: PathBuf,
    /// Its profile folder, which is made when it is missing. A relative one is made absolute.
    pub folder: PathBuf,
    /// Only the switches it cannot do without.
    pub plain: bool,
    /// More switches, after our own.
    pub extra: Vec<String>,
}

/// Why a browser did not start. What ran of it was killed.
#[derive(Debug, thiserror::Error)]
pub enum StartError {
    /// The system does not run the program.
    #[error("the system cannot start it: {0}")]
    Program(#[source] io::Error),
    /// The folder cannot be made or looked at.
    #[error("its folder cannot be used: {0}")]
    Folder(#[source] io::Error),
    /// Nothing was started: without its cookies the browser would be signed out and not say so.
    #[error("its folder is held by {0}")]
    Held(String),
    /// It ended before it answered.
    #[error("it ended at once ({status})")]
    Ended { status: ExitStatus, said: String },
    /// It ran for so long and never answered.
    #[error("it gave no answer for {:.1} s", .after.as_secs_f32())]
    Silent { after: Duration, said: String },
}

impl StartError {
    /// The end of what the browser wrote.
    pub fn said(&self) -> &str {
        match self {
            StartError::Ended { said, .. } | StartError::Silent { said, .. } => said,
            _ => "",
        }
    }
}

/// A browser that runs; dropped, it is killed.
pub struct Browser {
    conn: Conn,
    child: Arc<sys::Child>,
    program: PathBuf,
    folder: PathBuf,
    version: String,
    said: Arc<Said>,
    /// The folder is its own until the process has ended, or was told to by `kill`.
    claim: Arc<Mutex<Option<Claim>>>,
    status: watch::Receiver<Option<ExitStatus>>,
    killed: AtomicBool,
}

impl Browser {
    /// Starts a browser and returns once it answers, or after `limit`. A folder that somebody holds is
    /// waited for a moment and never started on.
    pub async fn start(options: &Options, limit: Duration) -> Result<Browser, StartError> {
        let started = Instant::now();
        let until = started + limit;
        let folder = folder::absolute(&options.folder).map_err(StartError::Folder)?;
        let claim = Claim::take(&folder)
            .ok_or_else(|| StartError::Held("a browser that runs on it now".into()))?;
        // On a computer under load a killed browser was seen for 20 seconds.
        if let Some(busy) = folder::wait_free(&folder, limit / 2)
            .await
            .map_err(StartError::Folder)?
        {
            return Err(StartError::Held(busy.who));
        }

        let args = args::args(&folder, options.plain, &options.extra);
        let program = options.program.clone();
        // Not here: a virus scanner may hold up the start of a program. When the caller stops waiting,
        // the browser is dropped there, and so killed.
        let mut browser = tokio::task::spawn_blocking(move || {
            std::fs::create_dir_all(&folder).map_err(StartError::Folder)?;
            Browser::spawn(program, folder, args, claim).map_err(StartError::Program)
        })
        .await
        .map_err(|e| StartError::Program(io::Error::other(e)))??;

        #[derive(Deserialize)]
        struct Version {
            product: String,
        }
        let left = until.saturating_duration_since(Instant::now());
        let session = browser.conn.browser();
        let asked = session.call_within::<Version>(left, "Browser.getVersion", ());
        match asked.await {
            Ok(version) => {
                browser.version = find::product_version(&version.product).to_string();
                browser.said.answered();
                Ok(browser)
            }
            Err(e) => {
                // The pipe closes a moment before the process has ended.
                if !matches!(e, cdp::Error::NoAnswer { .. }) {
                    let _ = timeout(Duration::from_secs(1), browser.ended()).await;
                }
                let status = *browser.status.borrow();
                if status.is_none() {
                    browser.kill();
                    // The caller's time is for its next try, which waits for the folder anyway.
                    let _ = timeout(Duration::from_millis(500), browser.ended()).await;
                }
                browser.said.settle().await;
                let said = browser.said();
                Err(match status {
                    Some(status) => StartError::Ended { status, said },
                    None => StartError::Silent {
                        after: started.elapsed(),
                        said,
                    },
                })
            }
        }
    }

    fn spawn(
        program: PathBuf,
        folder: PathBuf,
        args: Vec<std::ffi::OsString>,
        claim: Claim,
    ) -> io::Result<Browser> {
        let started = sys::start(&program, args)?;
        let child = Arc::new(started.child);
        claim.belongs_to(child.pid());
        let claim = Arc::new(Mutex::new(Some(claim)));
        let said = Arc::new(Said::new(child.pid()));
        let (ended, status) = watch::channel(None);
        // Kills it when one of the threads below cannot be made.
        let made = Conn::over(started.read, started.write).and_then(|conn| {
            let (of_child, of_claim, of_conn) = (child.clone(), claim.clone(), conn.clone());
            std::thread::Builder::new()
                .name("chrome-wait".into())
                .spawn(move || {
                    let status = of_child.wait();
                    of_claim.lock().take();
                    ended.send_replace(Some(status));
                    of_conn.close();
                })?;
            let of_said = said.clone();
            std::thread::Builder::new()
                .name("chrome-said".into())
                .spawn(move || of_said.read(started.said))?;
            Ok(conn)
        });
        let conn = made.inspect_err(|_| child.kill())?;
        Ok(Browser {
            conn,
            child,
            program,
            folder,
            version: String::new(),
            said,
            claim,
            status,
            killed: AtomicBool::new(false),
        })
    }

    pub fn conn(&self) -> &Conn {
        &self.conn
    }

    /// "159.0.8154.110"; empty when the browser says none.
    pub fn version(&self) -> &str {
        &self.version
    }

    pub fn program(&self) -> &Path {
        &self.program
    }

    /// Its profile folder, absolute.
    pub fn folder(&self) -> &Path {
        &self.folder
    }

    pub fn pid(&self) -> u32 {
        self.child.pid()
    }

    /// Returns when its process has ended.
    pub async fn ended(&self) {
        let mut status = self.status.clone();
        // An error means that the waiting thread is gone, and it goes with the process.
        let _ = status.wait_for(Option::is_some).await;
    }

    /// Asks it to quit, which is what writes its cookies, and kills it when it has not within `limit`.
    /// True when it still ran and quit in order: only then are they written. Not for a caller that may hang
    /// up: dropped, it waits no more.
    pub async fn quit(&self, limit: Duration) -> bool {
        let until = Instant::now() + limit;
        let ran = self.status.borrow().is_none();
        let session = self.conn.browser();
        tokio::select! {
            _ = session.call_within::<IgnoredAny>(limit, "Browser.close", ()) => {}
            () = self.ended() => {}
        }
        if timeout_at(until, self.ended()).await.is_err() {
            self.kill();
            let _ = timeout(DYING, self.ended()).await;
        }
        let in_order = self.status.borrow().is_some_and(|status| status.success());
        ran && in_order && !self.killed.load(Ordering::Relaxed)
    }

    /// Ends it at once. What it has not written is lost, its last cookies too. Its processes may hold the
    /// folder for a while longer; the next start waits for them.
    pub fn kill(&self) {
        if self.status.borrow().is_some() {
            return;
        }
        self.killed.store(true, Ordering::Relaxed);
        // What is left of it is a leftover from now on.
        self.claim.lock().take();
        self.child.kill();
        // Nobody asks it any more, also while its processes take their time.
        self.conn.close();
    }

    /// The end of what it wrote to its stderr, without what a page put there, addresses and secrets.
    pub fn said(&self) -> String {
        self.said.text()
    }
}

impl Drop for Browser {
    fn drop(&mut self) {
        self.kill();
    }
}
