#![allow(dead_code)] // Each test file uses a part of it.

use std::net::SocketAddr;
use std::path::Path;
use std::sync::Arc;
use std::time::{Duration, Instant};

use fixture::Site;
use host::{Caller, Config, Host, Open, Outcome, Times, Turn};
use page::SnapshotOptions;
use store::{Holder, Settings, Store};
use tokio::sync::{Mutex, MutexGuard};

static ONE: Mutex<()> = Mutex::const_new(());

/// A host with a real Chrome, and the test site.
pub(crate) struct World {
    pub(crate) host: Host,
    pub(crate) site: Site,
    pub(crate) data: Arc<tempfile::TempDir>,
    pub(crate) settings: Settings,
    pub(crate) times: Times,
    _alone: MutexGuard<'static, ()>,
}

pub(crate) fn host(data: &Path, settings: &Settings, times: Times) -> Host {
    let extra = std::env::var("DURABLEBROWSERS_TEST_CHROME_ARGS").unwrap_or_default();
    Host::new(Config {
        data: data.to_path_buf(),
        store: Arc::new(Store::open(data).unwrap()),
        settings: settings.clone(),
        chrome_args: extra.split_whitespace().map(str::to_string).collect(),
        daemon: SocketAddr::from(([127, 0, 0, 1], 4330)),
        times,
    })
    .unwrap()
}

impl World {
    /// `None` when no real browser is wanted.
    pub(crate) async fn start(settings: Settings, times: Times) -> Option<World> {
        std::env::var_os("DURABLEBROWSERS_REAL_CHROME")?;
        let alone = ONE.lock().await;
        let data = tempfile::tempdir().unwrap();
        // The host reads its settings again as it runs.
        let toml = format!("max_live = {}\n", settings.max_live);
        std::fs::write(data.path().join("config.toml"), toml).unwrap();
        Some(World {
            host: host(data.path(), &settings, times),
            site: Site::start().await,
            data: Arc::new(data),
            settings,
            times,
            _alone: alone,
        })
    }

    pub(crate) async fn turn(&self, who: &Caller) -> Turn {
        self.host.turn(who, None, true).await.unwrap()
    }

    pub(crate) async fn open(&self, who: &Caller, open: Open) -> Turn {
        self.host.open(who, open).await.unwrap()
    }

    pub(crate) async fn go(&self, turn: &Turn, path: &str) {
        let url = format!("{}{path}", self.site.url());
        turn.page().navigate(&url).await.unwrap();
        turn.step(Outcome {
            page: turn.page().info().await.ok(),
            step: None,
        });
    }

    pub(crate) async fn sign_in(&self, turn: &Turn) {
        self.go(turn, "/login/submit?user=ada").await;
        assert!(text(turn).await.contains("Signed in as ada"));
    }

    /// Whom the test site takes the browser for.
    pub(crate) async fn account(&self, turn: &Turn) -> String {
        self.go(turn, "/account").await;
        let text = text(turn).await;
        let (_, name) = text.split_once("Signed in as ").expect("the account");
        name.chars().take_while(|c| c.is_alphanumeric()).collect()
    }

    /// The processes that are a browser's first.
    pub(crate) fn browsers(&self) -> Vec<u32> {
        let all = chrome::process::list(self.data.path()).unwrap();
        all.iter()
            .filter(|p| p.kind == "browser")
            .map(|p| p.pid)
            .collect()
    }

    /// Ends the browsers as a crash does, before they write anything.
    pub(crate) async fn crash(&self) {
        for pid in self.browsers() {
            signal(pid, "KILL");
        }
        until("they are gone", || self.browsers().is_empty()).await;
        // The host hears of it a moment later.
        tokio::time::sleep(Duration::from_millis(200)).await;
    }

    pub(crate) async fn end(self) {
        self.host.stop().await;
        assert_eq!(self.host.running().sessions, 0);
        assert!(self.browsers().is_empty(), "{:?}", self.browsers());
    }
}

/// A run of a client in the project "shop".
pub(crate) fn run(instance: &str) -> Caller {
    Caller {
        holder: Holder {
            key: "k_a".into(),
            label: "claude-code".into(),
            agent: "claude-code".into(),
            instance: instance.into(),
            ..Holder::default()
        },
        project: None,
        files: true,
    }
}

pub(crate) fn on(profile: &str) -> Open {
    Open {
        profile: Some(profile.into()),
        ..Open::default()
    }
}

pub(crate) async fn text(turn: &Turn) -> String {
    let page = turn.page();
    page.snapshot(&SnapshotOptions::default())
        .await
        .unwrap()
        .text
}

/// The value of a script in the page that is selected.
pub(crate) async fn js(turn: &Turn, script: &str) -> String {
    let limit = Duration::from_secs(5);
    let value = turn.page().evaluate(script, None, limit, 0).await;
    value.unwrap().text
}

/// `KILL`, `STOP` or `CONT` for one process.
#[cfg(unix)]
pub(crate) fn signal(pid: u32, name: &str) {
    let done = std::process::Command::new("kill")
        .args([&format!("-{name}"), &pid.to_string()])
        .status();
    assert!(done.unwrap().success());
}

#[cfg(windows)]
pub(crate) fn signal(pid: u32, name: &str) {
    let call = match name {
        "KILL" => format!("Stop-Process -Force -Id {pid}"),
        "STOP" => suspend("NtSuspendProcess", pid),
        "CONT" => suspend("NtResumeProcess", pid),
        _ => panic!("{name}"),
    };
    let done = std::process::Command::new("powershell")
        .args(["-NoProfile", "-Command", &call])
        .status();
    assert!(done.unwrap().success());
}

#[cfg(windows)]
fn suspend(call: &str, pid: u32) -> String {
    format!(
        "Add-Type -Namespace W -Name N -MemberDefinition '[DllImport(\"ntdll.dll\")] public static extern int {call}(IntPtr process);'; \
         exit [W.N]::{call}((Get-Process -Id {pid}).Handle)"
    )
}

/// What a crash would lose is read a moment after a call.
pub(crate) async fn settled() {
    tokio::time::sleep(Duration::from_millis(2500)).await;
}

pub(crate) async fn until(what: &str, is: impl Fn() -> bool) {
    let end = Instant::now() + Duration::from_secs(20);
    while !is() {
        assert!(Instant::now() < end, "not in time: {what}");
        tokio::time::sleep(Duration::from_millis(10)).await;
    }
}
