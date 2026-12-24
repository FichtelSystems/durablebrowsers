//! With a real Chrome, only with DURABLEBROWSERS_REAL_CHROME=1. One at a time: each test takes the lock,
//! so that the times it tells are its own.

mod common;

use std::io::{BufRead, BufReader};
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::time::{Duration, Instant};

use chrome::{Browser, Cause, Kind, Launcher, Options, StartError};
use common::{folder, stand_in};
use fixture::Site;
use serde_json::{Value, json};
use tokio::sync::{Mutex, MutexGuard};

/// What a caller of the repair gives.
const LIMIT: Duration = Duration::from_secs(20);

/// Where the time is not the question: a build beside the test makes Chrome slow to quit and to die.
const PATIENCE: Duration = Duration::from_secs(90);

async fn alone() -> Option<MutexGuard<'static, ()>> {
    static ONE: Mutex<()> = Mutex::const_new(());
    std::env::var_os("DURABLEBROWSERS_REAL_CHROME")?;
    Some(ONE.lock().await)
}

fn extra() -> Vec<String> {
    let args = std::env::var("DURABLEBROWSERS_TEST_CHROME_ARGS").unwrap_or_default();
    args.split_whitespace().map(str::to_string).collect()
}

fn program() -> PathBuf {
    let found = chrome::find(None);
    found.first().expect("a Chrome").path.clone()
}

fn options(folder: &Path) -> Options {
    Options {
        program: program(),
        folder: folder.to_path_buf(),
        plain: false,
        extra: extra(),
    }
}

async fn start(folder: &Path) -> Browser {
    let at = Instant::now();
    let browser = Browser::start(&options(folder), PATIENCE).await;
    let browser = browser.unwrap_or_else(|e| panic!("{e}: {}", e.said()));
    eprintln!("  answered after {:?}", at.elapsed());
    browser
}

async fn quit(browser: &Browser) {
    let at = Instant::now();
    assert!(browser.quit(PATIENCE).await, "it was killed");
    eprintln!("  quit after {:?}", at.elapsed());
}

/// The text of a page, once it has loaded.
async fn read(browser: &Browser, address: &str) -> String {
    let conn = browser.conn();
    let target: Value = conn
        .browser()
        .call("Target.createTarget", json!({"url": "about:blank"}))
        .await
        .unwrap();
    let attached: Value = conn
        .browser()
        .call(
            "Target.attachToTarget",
            json!({"targetId": target["targetId"], "flatten": true}),
        )
        .await
        .unwrap();
    let page = conn.session(attached["sessionId"].as_str().unwrap());
    let (tx, mut loaded) = tokio::sync::mpsc::unbounded_channel();
    page.on("Page.loadEventFired", move |_| {
        let _ = tx.send(());
    })
    .keep();
    page.tell("Page.enable", ()).await.unwrap();
    page.tell("Page.navigate", json!({"url": address}))
        .await
        .unwrap();
    tokio::time::timeout(LIMIT, loaded.recv())
        .await
        .expect("it loads");
    let text: Value = page
        .call(
            "Runtime.evaluate",
            json!({"expression": "document.body.innerText", "returnByValue": true}),
        )
        .await
        .unwrap();
    text["result"]["value"].as_str().unwrap().to_string()
}

async fn sign_in(browser: &Browser, site: &Site) {
    let page = read(browser, &format!("{}/login/submit?user=ada", site.url())).await;
    assert!(page.contains("Signed in as ada"), "{page}");
}

async fn is_signed_in(browser: &Browser, site: &Site) -> bool {
    read(browser, &format!("{}/account", site.url()))
        .await
        .contains("Signed in as ada")
}

/// How long the folder is held after a browser ended or was killed.
async fn until_free(data: &Path, folder: &Path) -> Duration {
    let at = Instant::now();
    loop {
        let holders = chrome::folder::holders(data, folder).unwrap();
        if holders.is_empty() && chrome::folder::held_file(folder).unwrap().is_none() {
            return at.elapsed();
        }
        assert!(at.elapsed() < PATIENCE, "{holders:?}");
        tokio::time::sleep(Duration::from_millis(20)).await;
    }
}

#[tokio::test]
async fn a_login_is_there_after_a_quit_and_after_a_kill() {
    let Some(_one) = alone().await else { return };
    eprintln!("a login:");
    let site = Site::start().await;
    let data = folder();
    let profile = data.path().join("p 1");
    let browser = start(&profile).await;
    eprintln!("  {} {}", browser.program().display(), browser.version());
    assert!(chrome::newer(browser.version(), "100.0.0.0"));
    sign_in(&browser, &site).await;
    quit(&browser).await;

    let browser = start(&profile).await;
    assert!(is_signed_in(&browser, &site).await, "after a quit");
    browser.kill();
    // At once: the start itself waits until the killed one is gone.
    let browser = start(&profile).await;
    assert!(is_signed_in(&browser, &site).await, "after a kill");
    quit(&browser).await;
    eprintln!("  free after {:?}", until_free(data.path(), &profile).await);
}

#[tokio::test]
async fn a_relative_folder_is_made_absolute() {
    let Some(_one) = alone().await else { return };
    eprintln!("a relative folder:");
    let here = tempfile::tempdir_in(std::env::current_dir().unwrap()).unwrap();
    let relative = Path::new(here.path().file_name().unwrap()).join("p");
    assert!(relative.is_relative());
    let browser = start(&relative).await;
    assert_eq!(browser.folder(), here.path().join("p"));
    quit(&browser).await;
    assert!(here.path().join("p").join("Default").is_dir());
    until_free(here.path(), &here.path().join("p")).await;
}

#[tokio::test]
async fn what_a_browser_costs_is_told() {
    let Some(_one) = alone().await else { return };
    eprintln!("processes:");
    let site = Site::start().await;
    let data = folder();
    let browser = start(&data.path().join("p")).await;
    read(&browser, &format!("{}/article", site.url())).await;
    let at = Instant::now();
    let list = chrome::process::list(data.path()).unwrap();
    eprintln!("  listed in {:?}", at.elapsed());
    for p in &list {
        eprintln!("  {} {} MB {:?}", p.kind, p.private >> 20, p.cpu);
    }
    let main = list.iter().find(|p| p.kind == "browser").unwrap();
    assert_eq!(main.pid, browser.pid());
    assert!(main.private > 1 << 20 && main.cpu > Duration::ZERO);
    assert!(list.iter().any(|p| p.kind == "renderer"));
    assert!(chrome::process::total_memory() > 1 << 30);
    // A browser in use is no leftover.
    let ended = chrome::folder::end_holders(data.path(), browser.folder()).unwrap();
    assert_eq!(ended, 0);
    quit(&browser).await;
}

#[tokio::test]
async fn a_page_writes_nothing_into_what_the_browser_said() {
    let Some(_one) = alone().await else { return };
    let data = folder();
    let browser = start(&data.path().join("p")).await;
    let page = "data:text/html,<body>x<script>
        console.error('first-secret%5Cn[1:2:1206/101112.131415:ERROR:x.cc:1] second-secret');
        console.warn('https://shop.test/third-secret');
        setTimeout(() => { throw new Error('fourth-secret') }, 0)</script>";
    read(&browser, page).await;
    tokio::time::sleep(Duration::from_millis(500)).await;
    quit(&browser).await;
    let said = browser.said();
    eprintln!("said:\n{said}");
    assert!(!said.contains("secret") && !said.contains("shop"));
}

/// A Chrome somebody opened by hand on a folder. Killed when the test ends.
struct ByHand(Child);

impl ByHand {
    async fn open(data: &Path, folder: &Path) -> ByHand {
        let mut command = Command::new(program());
        command
            .args(["--headless=new", "--disable-gpu", "--no-first-run"])
            .arg(format!("--user-data-dir={}", folder.display()))
            .args(extra())
            .arg("about:blank")
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null());
        let open = ByHand(command.spawn().unwrap());
        let until = Instant::now() + LIMIT;
        while chrome::folder::holders(data, folder).unwrap().len() < 3 {
            assert!(Instant::now() < until, "it does not run");
            tokio::time::sleep(Duration::from_millis(50)).await;
        }
        open
    }
}

impl Drop for ByHand {
    fn drop(&mut self) {
        let _ = self.0.kill();
        let _ = self.0.wait();
    }
}

#[tokio::test]
async fn a_folder_that_another_browser_holds_is_not_started_on() {
    let Some(_one) = alone().await else { return };
    eprintln!("a held folder:");
    let data = folder();
    let held = data.path().join("p");
    let mut by_hand = ByHand::open(data.path(), &held).await;

    let at = Instant::now();
    let start = Browser::start(&options(&held), LIMIT).await;
    let Err(StartError::Held(who)) = start else {
        panic!("it started")
    };
    eprintln!("  start refused after {:?}: {who}", at.elapsed());

    let launcher = Launcher::new(data.path().to_path_buf(), None).with_extra(extra());
    let at = Instant::now();
    let Err(broken) = launcher.start(Kind::Profile(held.clone()), LIMIT).await else {
        panic!("it started")
    };
    eprintln!("  given up after {:?}: {broken}", at.elapsed());
    assert!(matches!(broken.cause, Cause::Held(_)));

    let at = Instant::now();
    let shared = launcher.start(Kind::Shared(held.clone()), LIMIT).await;
    let shared = shared.unwrap();
    eprintln!("  shared after {:?}: {:?}", at.elapsed(), shared.repaired);
    assert_eq!(shared.browser.folder(), data.path().join("p-2"));
    quit(&shared.browser).await;

    // Nobody ended it.
    assert!(by_hand.0.try_wait().unwrap().is_none());
    drop(by_hand);
    eprintln!("  free after {:?}", until_free(data.path(), &held).await);
}

#[tokio::test]
async fn a_daemon_that_is_killed_takes_its_browser_along() {
    let Some(_one) = alone().await else { return };
    eprintln!("a killed daemon:");
    let data = folder();
    let profile = data.path().join("p");
    let mut daemon = Command::new(stand_in(data.path(), "daemon"))
        .arg(program())
        .arg(&profile)
        .args(extra())
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    let mut pid = String::new();
    BufReader::new(daemon.stdout.take().unwrap())
        .read_line(&mut pid)
        .unwrap();
    let pid: u32 = pid.trim().parse().unwrap();
    let holders = chrome::folder::holders(data.path(), &profile).unwrap();
    eprintln!("  {} processes", holders.len());
    assert!(holders.iter().any(|h| h.pid == pid && h.ours));
    daemon.kill().unwrap();
    daemon.wait().unwrap();
    let gone = until_free(data.path(), &profile).await;
    eprintln!("  all gone after {gone:?}");
    quit(&start(&profile).await).await;
}

/// Starts through the repair and tells how it went.
async fn repaired(what: &str, launcher: &Launcher, kind: Kind) -> chrome::Started {
    let at = Instant::now();
    let started = launcher.start(kind, LIMIT).await;
    let started = started.unwrap_or_else(|b| panic!("{b} {:?} {}", b.tried, b.said));
    eprintln!("{what}: {:?}, {:?}", at.elapsed(), started.repaired);
    assert!(at.elapsed() < LIMIT);
    started
}

#[tokio::test]
async fn a_shared_folder_that_is_broken_is_made_new() {
    let Some(_one) = alone().await else { return };
    let data = folder();
    let launcher = Launcher::new(data.path().to_path_buf(), None).with_extra(extra());
    let pool = data.path().join("pool");
    std::fs::write(&pool, "").unwrap();
    let kind = Kind::Shared(pool.clone());
    let started = repaired("a file in place of the folder", &launcher, kind).await;
    assert!(started.repaired.is_some());
    quit(&started.browser).await;
}

#[tokio::test]
async fn a_program_that_fails_is_replaced_by_the_next() {
    let Some(_one) = alone().await else { return };
    let data = folder();
    for role in ["exits", "hangs"] {
        let programs = vec![stand_in(data.path(), role), program()];
        let launcher = Launcher::new(data.path().to_path_buf(), None)
            .with_extra(extra())
            .among(programs);
        let profile = || Kind::Profile(data.path().join(role));
        let started = repaired(role, &launcher, profile()).await;
        assert_eq!(started.browser.program(), program());
        quit(&started.browser).await;
        let started = repaired("  and the next start", &launcher, profile()).await;
        assert_eq!(started.repaired, None);
        quit(&started.browser).await;
    }
}

/// A container that was made anew has another name; the profile it left says it is in use there.
#[cfg(unix)]
#[tokio::test]
async fn a_lock_of_another_computer_is_removed() {
    let Some(_one) = alone().await else { return };
    let data = folder();
    let profile = data.path().join("p");
    std::fs::create_dir_all(&profile).unwrap();
    std::os::unix::fs::symlink("another-computer-4711", profile.join("SingletonLock")).unwrap();
    let bare = Browser::start(&options(&profile), LIMIT).await;
    let Err(error) = bare else {
        panic!("Chrome takes no notice of it")
    };
    eprintln!("a lock of another computer: {error}\n{}", error.said());
    let launcher = Launcher::new(data.path().to_path_buf(), None).with_extra(extra());
    let started = repaired("  repaired", &launcher, Kind::Profile(profile)).await;
    assert!(started.repaired.unwrap().contains("lock"));
    quit(&started.browser).await;
}
