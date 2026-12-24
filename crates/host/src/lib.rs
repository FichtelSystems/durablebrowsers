//! Sessions and the browsers that carry them.
//!
//! A session is a record: whose it is, its tabs, its profile. The browser under it is its runtime, and can go
//! to sleep, crash or be replaced: the next call gets another one with the same tabs and logins. The only
//! place that starts or ends a runtime.

mod chromes;
mod disk;
mod fork;
mod house;
mod keep;
mod make;
mod marks;
mod present;
mod profiles;
mod room;
mod runtime;
mod seen;
mod session;
mod sleep;
mod start;
mod turn;
mod whose;

use std::collections::HashMap;
use std::net::SocketAddr;
use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::Duration;

use page::{Error, Kind};
use parking_lot::{Mutex, RwLock};
use secrets::Secrets;
use store::{Settings, Store};
use tokio::sync::{broadcast, watch};
use tokio::time::Instant;

pub use chromes::Running;
pub use present::Presence;
pub use profiles::{Known, Removed};
pub use seen::{Doing, Event, LastStep, Seen};
pub use sleep::Closed;
pub use start::ago;
pub use turn::{Outcome, Turn};
pub use whose::{Caller, Open, Size};

pub type Result<T> = std::result::Result<T, Error>;

/// The most a call waits for its browser: many clients give a call a minute.
const START: Duration = Duration::from_secs(45);

/// How often the window may miss a message before it is sent everything again.
const EVENTS: usize = 512;

/// How long things may take. Tests hurry.
#[derive(Clone, Copy, Debug)]
pub struct Times {
    /// Until a call gives up waiting for the one before it in the same session.
    pub turn: Duration,
    /// Until a call gives up waiting in line for a browser.
    pub line: Duration,
    /// Since when a browser has to be without a call to make room for another one.
    pub fresh: Duration,
    /// How long after its last call a browser still belongs to the conversation that left it.
    pub left: Duration,
    /// How long a call runs before its browser is asked whether it is still there.
    pub patience: Duration,
    /// How long a close waits for the call that it ended.
    pub close: Duration,
    /// How old what is kept of a profile's logins gets while nobody uses its browser: a page renews its
    /// token by itself.
    pub renew: Duration,
    /// How long the runs that are there take to say so to a daemon that was just started.
    pub greet: Duration,
}

impl Default for Times {
    fn default() -> Times {
        Times {
            turn: Duration::from_secs(30),
            line: Duration::from_secs(20),
            fresh: Duration::from_secs(120),
            left: Duration::from_secs(30 * 60),
            patience: Duration::from_secs(10),
            close: Duration::from_secs(5),
            renew: Duration::from_secs(60),
            greet: Duration::from_secs(4),
        }
    }
}

pub struct Config {
    /// The data folder.
    pub data: PathBuf,
    pub store: Arc<Store>,
    pub settings: Settings,
    /// More switches for every browser.
    pub chrome_args: Vec<String>,
    /// The daemon's own address, which no page reaches.
    pub daemon: SocketAddr,
    pub times: Times,
}

/// A clone is the same host.
#[derive(Clone)]
pub struct Host(Arc<Inner>);

pub(crate) struct Inner {
    pub(crate) data: PathBuf,
    pub(crate) store: Arc<Store>,
    pub(crate) secrets: Secrets,
    pub(crate) settings: RwLock<Settings>,
    pub(crate) daemon: SocketAddr,
    pub(crate) times: Times,
    pub(crate) started: Instant,
    pub(crate) launcher: chrome::Launcher,
    /// Every session that is not closed.
    pub(crate) sessions: Mutex<HashMap<String, Arc<session::Session>>>,
    /// Held while a call finds its session.
    pub(crate) picking: Mutex<()>,
    pub(crate) chromes: chromes::Chromes,
    pub(crate) room: room::Room,
    pub(crate) present: present::Present,
    pub(crate) events: broadcast::Sender<Event>,
    /// The daemon is ending: no browser starts any more.
    pub(crate) ending: watch::Sender<bool>,
}

impl Host {
    /// Takes over the sessions of the daemon before it, asleep, and keeps house from now on. Call it in a
    /// runtime, once a data folder.
    pub fn new(config: Config) -> Result<Host> {
        let Config {
            data,
            store,
            settings,
            chrome_args,
            daemon,
            times,
        } = config;
        let launcher =
            chrome::Launcher::new(data.clone(), settings.chrome.clone()).with_extra(chrome_args);
        let host = Host(Arc::new(Inner {
            room: room::Room::new(settings.max_live),
            secrets: Secrets::new(store.clone(), &data),
            data,
            store,
            settings: RwLock::new(settings),
            daemon,
            times,
            started: Instant::now(),
            launcher,
            sessions: Mutex::default(),
            picking: Mutex::default(),
            chromes: chromes::Chromes::default(),
            present: present::Present::default(),
            events: broadcast::Sender::new(EVENTS),
            ending: watch::Sender::new(false),
        }));
        host.take_over()?;
        // Before anybody has the host: a folder that comes later belongs to a browser of its own.
        let left = house::left_in_pool(&host.0.data);
        house::keep(&host, left);
        Ok(host)
    }

    pub fn settings(&self) -> Settings {
        self.0.settings.read().clone()
    }

    /// The daemon's store, for what is not about browsers.
    pub fn store(&self) -> &Arc<Store> {
        &self.0.store
    }

    /// What the owner stored for logins.
    pub fn secrets(&self) -> &Secrets {
        &self.0.secrets
    }

    /// The data folder.
    pub fn data(&self) -> &Path {
        &self.0.data
    }

    /// Whether the daemon is about to end: no browser starts any more.
    pub fn is_ending(&self) -> bool {
        *self.0.ending.borrow()
    }

    /// Returns when the daemon is about to end.
    pub async fn ending(&self) {
        let mut ending = self.0.ending.subscribe();
        // The host holds the other end.
        let _ = ending.wait_for(|ending| *ending).await;
    }

    pub(crate) fn event(&self, event: Event) {
        // Nobody may be looking.
        let _ = self.0.events.send(event);
    }
}

/// The database failing is the daemon's trouble; the agent can only try again.
pub(crate) fn stored(e: store::Error) -> Error {
    Error::new(
        Kind::Browser,
        format!(
            "The daemon's database failed: {e}. Call again; `durablebrowsers doctor` checks it."
        ),
    )
}
