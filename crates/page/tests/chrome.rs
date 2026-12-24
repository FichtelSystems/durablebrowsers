//! A real Chrome for a test: headless, on a temporary profile.
#![allow(dead_code, unreachable_pub)]

use std::time::Duration;

use ::chrome::{Kind, Launcher};
use cdp::Conn;
use serde_json::{Value, json};
use tokio::sync::{Semaphore, SemaphorePermit};

/// Whether tests on a real Chrome were asked for.
pub fn wanted() -> bool {
    std::env::var_os("DURABLEBROWSERS_REAL_CHROME").is_some_and(|v| v == "1")
}

/// A Chrome that ends with this.
pub struct Chrome {
    pub conn: Conn,
    /// Its first tab.
    pub target: String,
    _browser: ::chrome::Browser,
    _profile: tempfile::TempDir,
    _room: SemaphorePermit<'static>,
}

/// So many run at once: tests that measure time need a computer that answers.
static ROOM: Semaphore = Semaphore::const_new(3);

impl Chrome {
    pub async fn start() -> Chrome {
        // Names that lead to this computer, as one of an attacker's own does.
        Chrome::start_with(&["--host-resolver-rules=MAP *.test 127.0.0.1"]).await
    }

    pub async fn start_with(args: &[&str]) -> Chrome {
        let room = ROOM.acquire().await.expect("room for a browser");
        let profile = tempfile::tempdir().expect("a folder for the profile");
        let mut switches = vec![
            "--site-per-process".to_string(),
            "--window-size=1440,900".to_string(),
        ];
        switches.extend(args.iter().map(|arg| arg.to_string()));
        let folder = Kind::Shared(profile.path().join("chrome"));
        let started = Launcher::new(profile.path().to_path_buf(), None)
            .start_with(folder, Duration::from_secs(60), &switches)
            .await
            .expect("a Chrome that starts");
        let conn = started.browser.conn().clone();
        let targets: Value = conn
            .browser()
            .call_within(Duration::from_secs(60), "Target.getTargets", ())
            .await
            .expect("Chrome's targets");
        let target = targets["targetInfos"]
            .as_array()
            .and_then(|all| all.iter().find(|t| t["type"] == "page"))
            .and_then(|t| t["targetId"].as_str())
            .expect("a tab")
            .to_string();
        Chrome {
            conn,
            target,
            _browser: started.browser,
            _profile: profile,
            _room: room,
        }
    }

    /// A new browser context, as a session without a profile has one.
    pub async fn context(&self) -> String {
        let made: Value = self
            .conn
            .browser()
            .call("Target.createBrowserContext", ())
            .await
            .expect("a context");
        made["browserContextId"].as_str().expect("its id").into()
    }

    /// A new empty tab.
    pub async fn tab(&self, context: Option<&str>) -> String {
        let mut params = json!({"url": "about:blank"});
        if let Some(context) = context {
            params["browserContextId"] = context.into();
        }
        let made: Value = self
            .conn
            .browser()
            .call("Target.createTarget", params)
            .await
            .expect("a tab");
        made["targetId"].as_str().expect("its id").into()
    }
}
