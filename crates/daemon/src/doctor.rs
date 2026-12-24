//! `durablebrowsers doctor`: tries everything an agent needs, one after the other, and says or repairs what
//! does not work.

use std::path::Path;
use std::time::{Duration, Instant};

use anyhow::bail;
use connect::State;
use hyper::Method;
use store::Settings;

use crate::ask::Ask;
use crate::commands::text;
use crate::{lock, places};

const START: Duration = Duration::from_secs(45);

/// Prints a line for each thing it tried and counts what is wrong.
#[derive(Default)]
struct Found {
    wrong: usize,
}

impl Found {
    fn good(&self, what: &str, said: impl std::fmt::Display) {
        println!("ok    {what:<9} {said}");
    }

    fn wrong(&mut self, what: &str, said: impl std::fmt::Display) {
        self.wrong += 1;
        println!("WRONG {what:<9} {said}");
    }
}

pub(crate) async fn doctor(data: &Path, fix: bool) -> anyhow::Result<()> {
    let mut found = Found::default();
    let program = std::env::current_exe().unwrap_or_default();
    found.good(
        "program",
        format!("{} {}", env!("CARGO_PKG_VERSION"), program.display()),
    );
    settings(data, &mut found);
    daemon(data, fix, &mut found).await;
    claude(data, fix, &mut found).await;
    // Last: from here on everything this process starts ends with it, which a daemon must not.
    chrome(data, &mut found).await;
    if found.wrong == 0 {
        return Ok(());
    }
    if fix {
        bail!("{} of it could not be put right by itself", found.wrong);
    }
    bail!("run `durablebrowsers doctor --fix` to put right what can be");
}

fn settings(data: &Path, found: &mut Found) {
    if !data.is_dir() {
        found.good(
            "data",
            format!("{} is made by the first start", data.display()),
        );
        return;
    }
    let loaded = Settings::load(data);
    if loaded.problems.is_empty() {
        found.good("data", data.display());
    }
    for problem in loaded.problems {
        found.wrong("settings", format!("{problem}; the default is used"));
    }
}

async fn daemon(data: &Path, fix: bool, found: &mut Found) {
    let ours = env!("CARGO_PKG_VERSION");
    let runs = lock::is_held(data);
    if !runs && !fix {
        found.good(
            "daemon",
            "does not run; the next call of an agent starts it",
        );
        return;
    }
    let ask = if fix {
        Ask::starting(data)
    } else {
        Ask::running(data)
    };
    match ask.owner(Method::GET, "/owner/status", None).await {
        Ok(now) if now["version"] == ours => found.good(
            "daemon",
            format!("{} browsers run, {} sleep", now["sessions"], now["asleep"]),
        ),
        Ok(now) => found.wrong(
            "daemon",
            format!(
                "is of version {}: `durablebrowsers stop` ends it, and the next call starts this one",
                text(&now["version"])
            ),
        ),
        Err(e) => found.wrong("daemon", e),
    }
}

async fn claude(data: &Path, fix: bool, found: &mut Found) {
    let connector = match places::connector(data) {
        Ok(connector) => connector,
        Err(e) => return found.wrong("claude", e),
    };
    let mut repaired = Vec::new();
    if fix {
        for (place, did) in connector.repair().await {
            if !did.is_empty() {
                println!("fixed claude    {}: {}", place.name, did.join("; "));
            }
            repaired.push(place);
        }
    }
    let places = places::with_repaired(connector.places().await, &repaired);
    if places.is_empty() {
        found.good("claude", "Claude Code is not on this computer");
    }
    for place in places {
        match place.state {
            State::Broken => found.wrong("claude", places::line(&place)),
            _ => found.good("claude", places::line(&place)),
        }
    }
}

/// Starts a real browser and ends it again.
async fn chrome(data: &Path, found: &mut Found) {
    if let Err(e) = chrome::end_with_us() {
        return found.wrong("chrome", e);
    }
    let chosen = Settings::load(data).settings.chrome;
    let folder = data.join("pool").join(store::new_id("doctor-", 8));
    let launcher = chrome::Launcher::new(data.to_path_buf(), chosen);
    let began = Instant::now();
    match launcher
        .start(chrome::Kind::Shared(folder.clone()), START)
        .await
    {
        Ok(started) => {
            let took = began.elapsed().as_secs_f64();
            let browser = started.browser;
            let line = format!(
                "{} started in {took:.1} s, {}",
                browser.version(),
                browser.program().display()
            );
            match started.repaired {
                None => found.good("chrome", line),
                Some(how) => found.good("chrome", format!("{line}; {how}")),
            }
            browser.quit(Duration::from_secs(20)).await;
        }
        Err(broken) => {
            found.wrong("chrome", &broken);
            for tried in broken.tried {
                println!("      tried     {tried}");
            }
        }
    }
    let _ = std::fs::remove_dir_all(folder);
}
