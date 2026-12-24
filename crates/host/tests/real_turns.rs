//! Calls on a real Chrome that get in each other's way: a close beside a start, a fork, a slow browser, a
//! full room. Does nothing without DURABLEBROWSERS_REAL_CHROME=1.

mod world;

use std::time::Duration;

#[cfg(unix)]
use host::Event;
use host::{Caller, Open, Times, Turn};
#[cfg(unix)]
use page::Kind;
#[cfg(unix)]
use store::State;
use store::{Project, Settings};
use world::{World, js, on, run, settled, signal, text, until};

/// Chrome under a script that waits before its first start, until the file beside it is gone.
#[cfg(unix)]
fn slow_chrome(folder: &std::path::Path) -> std::path::PathBuf {
    use std::os::unix::fs::PermissionsExt;
    let real = chrome::find(None).first().expect("a Chrome").path.clone();
    let program = folder.join("chrome");
    let slow = folder.join("slow");
    std::fs::write(&slow, "").unwrap();
    let script = format!(
        "#!/bin/sh\nif [ \"$1\" != --version ] && rm '{}' 2>/dev/null; then sleep 2; fi\nexec '{}' \"$@\"\n",
        slow.display(),
        real.display()
    );
    std::fs::write(&program, script).unwrap();
    std::fs::set_permissions(&program, std::fs::Permissions::from_mode(0o755)).unwrap();
    program
}

#[cfg(unix)]
#[tokio::test(flavor = "multi_thread")]
async fn a_session_that_is_closed_while_its_browser_starts_leaves_nothing_behind() {
    let program = tempfile::tempdir().unwrap();
    for keep in [false, true] {
        if std::env::var_os("DURABLEBROWSERS_REAL_CHROME").is_none() {
            return;
        }
        let settings = Settings {
            chrome: Some(slow_chrome(program.path())),
            ..Settings::default()
        };
        let times = Times {
            close: Duration::from_millis(200),
            ..Times::default()
        };
        let Some(w) = World::start(settings, times).await else {
            return;
        };
        let me = run("one");
        let opening = tokio::spawn({
            let (host, me) = (w.host.clone(), me.clone());
            async move { host.open(&me, on("shop")).await.map(|t| t.id().to_string()) }
        });
        until("it starts", || !w.host.look().unwrap().1.is_empty()).await;
        let closed = w.host.close(&me, None, keep).await.unwrap();
        let error = opening.await.unwrap().unwrap_err();
        assert_eq!(error.kind, Kind::Ended, "{error}");
        let row = w.host.store().session(&closed.session).unwrap().unwrap();
        let left = if keep { State::Asleep } else { State::Closed };
        assert_eq!(row.state, left);
        assert_eq!(w.host.running().sessions, 0);
        assert!(w.browsers().is_empty(), "{:?}", w.browsers());
        // The profile is free again, or its session wakes.
        let turn = w.open(&me, on("shop")).await;
        assert_eq!(turn.id() == closed.session, keep);
        drop(turn);
        w.end().await;
    }
}

#[tokio::test(flavor = "multi_thread")]
async fn a_fork_under_the_name_of_an_open_session_changes_nothing_in_it() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let me = run("one");
    let turn = w.open(&me, on("shop")).await;
    w.sign_in(&turn).await;
    drop(turn);
    let fork = Open {
        name: Some("x".into()),
        fork: true,
        ..on("shop")
    };
    let turn = w.open(&me, fork.clone()).await;
    let id = turn.id().to_string();
    assert_eq!(w.account(&turn).await, "ada");
    // Its own login from here on.
    w.go(&turn, "/login/submit?user=ada").await;
    drop(turn);
    w.host.close(&me, None, true).await.unwrap();
    let turn = w.open(&me, fork).await;
    assert_eq!(turn.id(), id);
    let said = turn.notes.join("; ");
    assert!(said.contains("were not copied into it"), "{said}");
    assert!(text(&turn).await.contains("Signed in as ada"));
    drop(turn);
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_shared_browser_that_was_slow_once_keeps_its_sessions() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let (one, two) = (run("one"), run("two"));
    let (_here, _also) = (w.host.present("one"), w.host.present("two"));
    let turn = w.turn(&one).await;
    let browser = turn.browser();
    w.sign_in(&turn).await;
    drop(turn);
    settled().await;
    let slow = w.browsers();
    assert_eq!(slow.len(), 1);
    signal(slow[0], "STOP");
    let opening = tokio::spawn({
        let host = w.host.clone();
        async move { host.turn(&two, None, true).await.map(|t| t.browser()) }
    });
    // A little more than a call for a new context may take.
    tokio::time::sleep(Duration::from_millis(5500)).await;
    signal(slow[0], "CONT");
    opening.await.unwrap().unwrap();
    assert_eq!(w.browsers().len(), 2);
    let turn = w.turn(&one).await;
    assert_eq!((turn.browser(), turn.notes.len()), (browser, 0));
    drop(turn);
    // It takes nobody else, and goes with its last session: no seat was forgotten.
    w.host.close(&one, None, false).await.unwrap();
    until("it ends", || !w.browsers().contains(&slow[0])).await;
    w.end().await;
}

/// Elsewhere the browser has ended before it can be stopped.
#[cfg(unix)]
#[tokio::test(flavor = "multi_thread")]
async fn calls_that_wait_for_room_put_one_browser_to_sleep_after_the_other() {
    let settings = Settings {
        max_live: 3,
        ..Settings::default()
    };
    let times = Times {
        fresh: Duration::ZERO,
        ..Times::default()
    };
    let Some(w) = World::start(settings, times).await else {
        return;
    };
    let runs: Vec<_> = ["a", "b", "c"].into_iter().map(run).collect();
    let _here: Vec<_> = runs
        .iter()
        .map(|r| w.host.present(&r.holder.instance))
        .collect();
    let mut first = 0;
    for me in &runs {
        drop(w.open(me, on(&me.holder.instance)).await);
        if first == 0 {
            first = w.browsers()[0];
        }
    }
    tokio::time::sleep(Duration::from_millis(100)).await;
    let (_, _, mut events) = w.host.look().unwrap();
    let opening = tokio::spawn({
        let host = w.host.clone();
        async move { host.open(&run("d"), on("d")).await.map(|t| t.id().len()) }
    });
    // Its browser takes long to end.
    loop {
        if let Event::Gone(_) = events.recv().await.unwrap() {
            signal(first, "STOP");
            break;
        }
    }
    tokio::time::sleep(Duration::from_millis(2500)).await;
    let asleep = w.host.running().asleep;
    signal(first, "CONT");
    // The session of the call that waits is the second one without a browser.
    assert_eq!(asleep, 2, "more than one was put to sleep");
    opening.await.unwrap().unwrap();
    assert_eq!(w.host.running().sessions, 3);
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_session_that_is_taken_over_reads_the_files_of_its_new_project_alone() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    // Not in the temporary folder, which every session may read.
    let root = tempfile::tempdir_in(env!("CARGO_TARGET_TMPDIR")).unwrap();
    let caller = |name: &str| {
        let folder = root.path().join(name);
        std::fs::create_dir_all(&folder).unwrap();
        std::fs::write(folder.join("index.html"), "<title>x</title>").unwrap();
        let path = folder.to_str().unwrap();
        let project: Project = w.host.store().ensure_project(path, "").unwrap();
        let mut caller = run(name);
        caller.holder.project = Some(project.id.clone());
        caller.project = Some(project);
        caller
    };
    let file = |of: &Caller| {
        let path = of.project.as_ref().unwrap().path.replace('\\', "/");
        format!("file:///{}/index.html", path.trim_start_matches('/'))
    };
    let (old, new) = (caller("old"), caller("new"));
    let turn = w.turn(&old).await;
    assert_eq!(turn.refused(&file(&old)), None);
    assert!(turn.refused(&file(&new)).is_some());
    let id = turn.id().to_string();
    drop(turn);
    let take = Open {
        session: Some(id.clone()),
        ..Open::default()
    };
    let turn = w.open(&new, take.clone()).await;
    assert!(turn.notes[0].contains("taken over"), "{:?}", turn.notes);
    assert!(turn.refused(&file(&old)).is_some());
    assert_eq!(turn.refused(&file(&new)), None);
    drop(turn);

    // Who may use no files has none in any browser: named, taken over, or woken.
    let keyed = Caller {
        files: false,
        ..caller("new")
    };
    let temporary = tempfile::NamedTempFile::with_suffix(".html").unwrap();
    let path = temporary.path().to_str().unwrap().replace('\\', "/");
    let temporary = format!("file:///{}", path.trim_start_matches('/'));
    let closed = |turn: &Turn| {
        for url in [&file(&old), &file(&new), &temporary] {
            let why = turn.refused(url).unwrap();
            assert!(why.contains("durablebrowsers mcp"), "{why}");
        }
    };
    closed(&w.host.turn(&keyed, Some(&id), false).await.unwrap());
    // The same browser is open again for who may.
    let turn = w.host.turn(&new, Some(&id), false).await.unwrap();
    assert_eq!(turn.refused(&file(&new)), None);
    assert_eq!(turn.refused(&temporary), None);
    turn.page().navigate(&file(&new)).await.unwrap();
    drop(turn);
    closed(&w.open(&keyed, take).await);
    settled().await;
    w.crash().await;
    let turn = w.host.turn(&keyed, Some(&id), false).await.unwrap();
    closed(&turn);
    assert_ne!(js(&turn, "document.title").await, "\"x\"");
    drop(turn);
    w.end().await;
}
