//! Each cause of a failed start and what repairs it, on programs that play a browser.

mod common;

use std::path::{Path, PathBuf};
use std::time::{Duration, Instant};

use chrome::{Broken, Browser, Cause, Kind, Launcher, Options, Started};
use common::{folder, stand_in};

const LIMIT: Duration = Duration::from_secs(20);

struct Place {
    root: tempfile::TempDir,
    launcher: Launcher,
}

impl Place {
    fn with(roles: &[&str]) -> Place {
        let root = folder();
        let programs = roles.iter().map(|r| stand_in(root.path(), r)).collect();
        let launcher = Launcher::new(root.path().join("data"), None).among(programs);
        Place { root, launcher }
    }

    fn program(&self, role: &str) -> PathBuf {
        self.root
            .path()
            .join(format!("program-{role}"))
            .join(format!("{role}{}", std::env::consts::EXE_SUFFIX))
    }

    fn data(&self) -> PathBuf {
        self.root.path().join("data")
    }

    /// The folder of a browser, with something in it that a fresh one has not.
    fn used(&self, name: &str) -> PathBuf {
        let folder = self.data().join(name);
        std::fs::create_dir_all(&folder).unwrap();
        std::fs::write(folder.join("broken"), "").unwrap();
        folder
    }

    async fn shared(&self) -> Result<Started, Broken> {
        self.launcher
            .start(Kind::Shared(self.used("pool")), LIMIT)
            .await
    }

    async fn profile(&self) -> Result<Started, Broken> {
        self.launcher
            .start(Kind::Profile(self.used("p_1")), LIMIT)
            .await
    }
}

fn broken(result: Result<Started, Broken>) -> Broken {
    match result {
        Ok(started) => panic!("it started: {:?}", started.repaired),
        Err(broken) => broken,
    }
}

#[tokio::test]
async fn a_sound_browser_needs_no_repair() {
    let place = Place::with(&["answers"]);
    let started = place.shared().await.unwrap();
    assert_eq!(started.repaired, None);
    assert_eq!(started.browser.version(), "1.2.3.4");
    assert_eq!(started.browser.folder(), place.data().join("pool"));
    assert!(started.browser.quit(Duration::from_secs(5)).await);
}

#[tokio::test]
async fn a_browser_that_crashed_did_not_quit_in_order() {
    let place = Place::with(&["answers"]);
    let browser = place.profile().await.unwrap().browser;
    let _ = browser.conn().browser().tell("Browser.crash", ()).await;
    browser.ended().await;
    assert!(!browser.quit(Duration::from_secs(5)).await);
}

#[tokio::test]
async fn once_is_tried_again() {
    let place = Place::with(&["once"]);
    let started = place.profile().await.unwrap();
    let repaired = started.repaired.unwrap();
    assert!(repaired.contains("it started on another try"), "{repaired}");
    assert!(started.browser.folder().join("broken").exists());
}

#[tokio::test]
async fn an_update_is_waited_for() {
    let place = Place::with(&["updates"]);
    let waiting = place.program("updates").with_file_name("new_chrome.exe");
    std::fs::write(&waiting, "").unwrap();
    let started = place.profile().await.unwrap();
    assert!(started.repaired.unwrap().contains("on another try"));
    assert!(!waiting.exists());
}

#[tokio::test]
async fn a_broken_shared_folder_is_made_new() {
    let place = Place::with(&["fussy"]);
    let started = place.shared().await.unwrap();
    let repaired = started.repaired.unwrap();
    assert!(
        repaired.contains("it started on a fresh folder"),
        "{repaired}"
    );
    assert!(!started.browser.folder().join("broken").exists());
}

#[tokio::test]
async fn a_file_in_place_of_a_shared_folder_goes() {
    let place = Place::with(&["answers"]);
    std::fs::create_dir_all(place.data()).unwrap();
    let pool = place.data().join("pool");
    std::fs::write(&pool, "").unwrap();
    let started = place
        .launcher
        .start(Kind::Shared(pool.clone()), LIMIT)
        .await
        .unwrap();
    assert!(started.repaired.is_some() && pool.is_dir());
}

#[tokio::test]
async fn a_profile_is_never_thrown_away() {
    let place = Place::with(&["fussy"]);
    let broken = broken(place.profile().await);
    assert!(matches!(broken.cause, Cause::Ended(_)), "{broken:?}");
    assert_eq!(broken.said, "stand-in: the folder is broken");
    assert!(place.data().join("p_1").join("broken").exists());
}

#[tokio::test]
async fn fewer_switches_help_and_are_kept_in_mind() {
    let place = Place::with(&["picky"]);
    let started = place.profile().await.unwrap();
    let repaired = started.repaired.unwrap();
    assert!(
        repaired.contains("it started with fewer switches"),
        "{repaired}"
    );
    let second = place.shared().await.unwrap();
    assert_eq!(second.repaired, None);
}

#[tokio::test]
async fn another_browser_helps_and_is_kept_in_mind_until_the_first_changes() {
    let place = Place::with(&["exits", "answers"]);
    let started = place.profile().await.unwrap();
    assert_eq!(started.browser.program(), place.program("answers"));
    assert!(started.repaired.is_some());
    let second = place.shared().await.unwrap();
    assert_eq!(second.repaired, None);
    drop((started.browser, second.browser));

    let update = place.program("exits").with_file_name("new_chrome.exe");
    std::fs::write(update, "").unwrap();
    let third = place.profile().await.unwrap();
    assert!(third.repaired.is_some());
}

#[tokio::test]
async fn a_program_that_never_answers_leaves_time_for_the_next() {
    let place = Place::with(&["hangs", "answers"]);
    let started = Instant::now();
    let result = place.shared().await.unwrap();
    assert_eq!(result.browser.program(), place.program("answers"));
    assert!(started.elapsed() < LIMIT, "{:?}", started.elapsed());
}

#[tokio::test]
async fn a_file_that_is_no_program_is_not_tried_twice() {
    let place = Place::with(&["answers"]);
    let bad = place.root.path().join("bad.exe");
    std::fs::write(&bad, "not a program").unwrap();
    let launcher = Launcher::new(place.data(), None).among(vec![bad]);
    let broken = broken(
        launcher
            .start(Kind::Profile(place.used("p_1")), LIMIT)
            .await,
    );
    assert!(matches!(broken.cause, Cause::Program(_)), "{broken:?}");
    assert_eq!(broken.tried.len(), 1);
}

#[tokio::test]
async fn what_a_failed_start_leaves_behind_is_ended() {
    let place = Place::with(&["leaves"]);
    let started = place.profile().await.unwrap();
    let folder = started.browser.folder();
    let holders = chrome::folder::holders(&place.data(), folder).unwrap();
    let pids: Vec<u32> = holders.iter().map(|h| h.pid).collect();
    assert_eq!(pids, [started.browser.pid()], "{holders:?}");
}

#[tokio::test]
async fn a_folder_in_use_is_never_started_on() {
    let place = Place::with(&["answers"]);
    let first = place.profile().await.unwrap().browser;
    let options = Options {
        program: place.program("answers"),
        folder: first.folder().to_path_buf(),
        plain: false,
        extra: Vec::new(),
    };
    let second = Browser::start(&options, LIMIT).await;
    assert!(matches!(second, Err(chrome::StartError::Held(_))));
    let broken = broken(place.profile().await);
    assert!(matches!(broken.cause, Cause::Held(_)), "{broken:?}");
    // It still runs: a browser in use is no leftover.
    let ended = chrome::folder::end_holders(&place.data(), first.folder());
    assert_eq!(ended.unwrap(), 0);
    assert!(first.quit(Duration::from_secs(5)).await);
    place.profile().await.unwrap();
}

#[tokio::test]
async fn an_answer_names_the_cause_and_what_to_do() {
    let place = Place::with(&["exits"]);
    let broken = broken(place.shared().await);
    // Again, a fresh folder and fewer switches, after the first.
    assert_eq!(broken.tried.len(), 4, "{:?}", broken.tried);
    let text = broken.to_string();
    assert!(
        text.contains("ends as soon as it starts") && text.contains("durablebrowsers doctor"),
        "{text}"
    );

    let nothing = Launcher::new(place.data(), None).among(vec![]);
    let start = nothing.start(Kind::Shared(place.used("pool")), LIMIT).await;
    let broken = self::broken(start);
    assert_eq!(broken.cause, Cause::NoBrowser);
}

#[tokio::test]
async fn a_folder_outside_the_data_folder_is_refused() {
    let place = Place::with(&["answers"]);
    let outside = place.root.path().join("else");
    let start = place
        .launcher
        .start(Kind::Shared(outside.clone()), LIMIT)
        .await;
    assert!(matches!(broken(start).cause, Cause::Folder(_)));
    assert!(!Path::new(&outside).exists());
}

#[tokio::test]
async fn a_caller_that_stops_waiting_leaves_no_browser() {
    let place = Place::with(&["hangs"]);
    let folder = place.used("p_1");
    let start = place.launcher.start(Kind::Profile(folder.clone()), LIMIT);
    assert!(
        tokio::time::timeout(Duration::from_secs(2), start)
            .await
            .is_err()
    );
    let until = Instant::now() + Duration::from_secs(5);
    while !chrome::folder::holders(&place.data(), &folder)
        .unwrap()
        .is_empty()
    {
        assert!(Instant::now() < until, "it still runs");
        tokio::time::sleep(Duration::from_millis(50)).await;
    }
}
