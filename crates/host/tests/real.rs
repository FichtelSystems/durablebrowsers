//! Sessions on a real Chrome: whose they are, and that they come back however their browser ended. Does
//! nothing without DURABLEBROWSERS_REAL_CHROME=1. One test at a time, so that times mean something.

mod world;

use std::time::{Duration, Instant};

use host::{Event, Open, Times};
use page::Kind;
use store::Settings;
use world::{World, host, run, settled, signal, text};

#[tokio::test(flavor = "multi_thread")]
async fn a_run_keeps_its_browser_and_the_next_one_goes_on_in_it() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let (one, two) = (run("one"), run("two"));
    let (here, _also) = (w.host.present("one"), w.host.present("two"));
    let turn = w.turn(&one).await;
    assert_eq!(turn.notes, ["new browser"]);
    let id = turn.id().to_string();
    w.sign_in(&turn).await;
    drop(turn);
    let turn = w.turn(&one).await;
    assert_eq!((turn.id(), turn.notes.len()), (id.as_str(), 0));
    drop(turn);

    // Another one at the same time has its own, without the first one's login.
    let turn = w.turn(&two).await;
    assert_ne!(turn.id(), id);
    w.go(&turn, "/account").await;
    assert!(text(&turn).await.contains("Signed in as nobody"));
    drop(turn);

    // Without a browser of its own a call that needs one says what opens it.
    let nobody = w.host.turn(&run("four"), None, false).await;
    let error = nobody.err().unwrap();
    assert!(error.text.contains("browser_navigate"), "{error}");

    // The first one ends; the next of its kind goes on where it was.
    drop(here);
    let turn = w.turn(&run("three")).await;
    assert_eq!(turn.id(), id);
    assert_eq!(turn.notes, ["the browser that was left in this project"]);
    assert!(text(&turn).await.contains("Signed in as ada"));
    drop(turn);

    // One beside the current one is never current.
    let new = Open {
        new: true,
        ..Open::default()
    };
    let more = w.open(&two, new.clone()).await;
    let more_id = more.id().to_string();
    assert!(more.notes[1].contains(&more_id), "{:?}", more.notes);
    drop(more);
    assert_ne!(w.turn(&two).await.id(), more_id);
    // With none beside it, because it is the first or the last one was closed, it is.
    w.host.close(&two, None, false).await.unwrap();
    for me in [&two, &run("five")] {
        let turn = w.open(me, new.clone()).await;
        let id = turn.id().to_string();
        assert!(turn.notes[1].contains(&id) && turn.notes[1].contains("it is your current"));
        drop(turn);
        assert_eq!(w.turn(me).await.id(), id);
    }
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_browser_that_slept_comes_back_as_it_was() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let me = run("one");
    let turn = w.turn(&me).await;
    w.sign_in(&turn).await;
    let url = format!("{}/article", w.site.url());
    turn.tabs().open(Some(&url)).await.unwrap();
    let id = turn.id().to_string();
    drop(turn);
    let closed = w.host.close(&me, None, true).await.unwrap();
    assert!(closed.asleep && closed.session == id);
    assert_eq!((w.host.running().sessions, w.host.running().asleep), (0, 1));

    let began = Instant::now();
    let turn = w.turn(&me).await;
    println!("woke in {:?}", began.elapsed());
    assert_eq!(turn.id(), id);
    assert!(turn.notes[0].starts_with("it slept for a moment; its page was loaded"));
    assert_eq!(turn.tabs().list().await.len(), 2);
    assert!(turn.page().info().await.unwrap().0.ends_with("/article"));
    w.go(&turn, "/account").await;
    assert!(
        text(&turn).await.contains("Signed in as ada"),
        "its login is gone"
    );
    drop(turn);

    // Closed, it is over, and says so to whoever still names it.
    w.host.close(&me, None, false).await.unwrap();
    let error = w.host.turn(&me, Some(&id), true).await.err().unwrap();
    assert_eq!(error.kind, Kind::Ended);
    assert!(!w.data.path().join("sessions").join(&id).exists());
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_profile_keeps_its_logins() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let on = |profile: &str, fork: bool| Open {
        profile: Some(profile.into()),
        fork,
        ..Open::default()
    };
    let (one, two) = (run("one"), run("two"));
    let (_here, _also) = (w.host.present("one"), w.host.present("two"));
    let turn = w.open(&one, on("shop", false)).await;
    assert_eq!(turn.profile().as_deref(), Some("shop"));
    let id = turn.id().to_string();
    w.sign_in(&turn).await;
    drop(turn);

    // While it is in use another one gets a copy of its logins, or is told how.
    let error = w.host.open(&two, on("shop", false)).await.err().unwrap();
    assert_eq!(error.kind, Kind::Busy);
    assert!(
        error.text.contains("\"fork\": true") && error.text.contains(&id),
        "{error}"
    );
    let turn = w.open(&two, on("shop", true)).await;
    w.go(&turn, "/account").await;
    assert!(
        text(&turn).await.contains("Signed in as ada"),
        "a fork has the logins"
    );
    drop(turn);

    // Closed and opened again, by another run.
    w.host.close(&one, None, false).await.unwrap();
    let turn = w.open(&two, on("shop", false)).await;
    assert_ne!(turn.id(), id);
    w.go(&turn, "/account").await;
    assert!(
        text(&turn).await.contains("Signed in as ada"),
        "the profile lost its login"
    );
    drop(turn);

    // A copy is a profile of its own; the original goes on.
    w.host.copy_profile("shop", "shop 2").await.unwrap();
    let turn = w.open(&one, on("shop 2", false)).await;
    w.go(&turn, "/account").await;
    assert!(
        text(&turn).await.contains("Signed in as ada"),
        "the copy has no login"
    );
    drop(turn);
    let known = w.host.profiles().unwrap();
    assert_eq!(known.len(), 2);
    assert!(
        known
            .iter()
            .all(|p| p.session.is_some() && p.sites.len() == 1),
        "{known:?}"
    );
    let error = w.host.delete_profile("shop 2").await.err().unwrap();
    assert!(error.text.contains("browser_close"), "{error}");
    w.host.close(&one, None, false).await.unwrap();
    w.host.delete_profile("shop 2").await.unwrap();
    assert_eq!(w.host.profiles().unwrap().len(), 1);
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_browser_that_crashed_is_replaced_with_its_page_and_login() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let shop = Open {
        profile: Some("shop".into()),
        ..Open::default()
    };
    // One of a shared browser and one on a profile, both in one crash each.
    for open in [Open::default(), shop] {
        let me = run("one");
        let turn = w.open(&me, open).await;
        let id = turn.id().to_string();
        w.sign_in(&turn).await;
        drop(turn);
        settled().await;
        let turn = w.turn(&me).await;
        let pids = w.browsers();
        for pid in &pids {
            signal(*pid, "KILL");
        }
        let ended = tokio::time::timeout(Duration::from_secs(5), turn.ended()).await;
        assert_eq!(ended.expect("the call is told").kind, Kind::Ended);
        assert!(turn.is_lost());
        drop(turn);

        let began = Instant::now();
        let turn = w.turn(&me).await;
        println!("replaced in {:?}", began.elapsed());
        assert_eq!(turn.id(), id);
        assert!(
            turn.notes[0].contains("It has a new one; its page was loaded again"),
            "{:?}",
            turn.notes
        );
        assert!(text(&turn).await.contains("Signed in as ada"));
        drop(turn);
        w.host.close(&me, None, false).await.unwrap();
    }
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_browser_that_hangs_is_ended_and_replaced() {
    let times = Times {
        patience: Duration::from_secs(1),
        ..Times::default()
    };
    let Some(w) = World::start(Settings::default(), times).await else {
        return;
    };
    let me = run("one");
    let turn = w.turn(&me).await;
    w.sign_in(&turn).await;
    drop(turn);
    settled().await;
    let turn = w.turn(&me).await;
    // One that only takes long is left alone.
    let long = tokio::time::timeout(Duration::from_secs(4), turn.ended()).await;
    assert!(long.is_err(), "it was ended though it answers");
    for pid in w.browsers() {
        signal(pid, "STOP");
    }
    let began = Instant::now();
    let error = tokio::time::timeout(Duration::from_secs(30), turn.ended()).await;
    println!("found out after {:?}", began.elapsed());
    assert!(error.unwrap().text.contains("did not answer any more"));
    drop(turn);
    let turn = w.turn(&me).await;
    assert!(text(&turn).await.contains("Signed in as ada"));
    drop(turn);
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_call_without_room_waits_until_somebody_does_not_need_theirs() {
    let settings = Settings {
        max_live: 1,
        ..Settings::default()
    };
    let times = Times {
        line: Duration::from_secs(3),
        fresh: Duration::from_secs(12),
        ..Times::default()
    };
    let Some(w) = World::start(settings, times).await else {
        return;
    };
    let (one, two) = (run("one"), run("two"));
    let (_here, _also) = (w.host.present("one"), w.host.present("two"));
    let turn = w.turn(&one).await;
    w.go(&turn, "/article").await;
    // It is used right now: nobody takes it away.
    let error = w.host.turn(&two, None, true).await.err().unwrap();
    assert_eq!(error.kind, Kind::Busy);
    assert!(error.text.contains("All 1 browsers"), "{error}");
    drop(turn);
    // Somebody waits, so it sleeps although it was used a moment ago, and comes back when its own call needs it.
    let turn = w.turn(&two).await;
    assert_eq!(w.host.running().sessions, 1);
    drop(turn);
    let turn = w.turn(&one).await;
    assert!(
        turn.notes[0].starts_with("it slept for"),
        "{:?}",
        turn.notes
    );
    assert!(turn.page().info().await.unwrap().0.ends_with("/article"));
    drop(turn);
    w.end().await;
}

/// A shared browser that carries nobody at the moment takes them for the next session in it.
#[tokio::test(flavor = "multi_thread")]
async fn new_rules_reach_a_browser_that_has_no_session() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let me = run("one");
    let blocked = "http://ads.localhost:9/";
    let turn = w.turn(&me).await;
    assert_eq!(turn.refused(blocked), None);
    drop(turn);
    w.host.close(&me, None, false).await.unwrap();
    let before = w.browsers();
    assert_eq!((before.len(), w.host.running().sessions), (1, 0));

    // The first look at the file is over by now.
    tokio::time::sleep(Duration::from_secs(2)).await;
    let toml = "blocked_hosts = [\"ads.localhost\"]\n";
    std::fs::write(w.data.path().join("config.toml"), toml).unwrap();
    tokio::time::sleep(Duration::from_secs(8)).await;
    let turn = w.turn(&me).await;
    assert_eq!(w.browsers(), before);
    let why = turn.refused(blocked).unwrap();
    assert!(why.contains("blocked hosts"), "{why}");
    drop(turn);
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn many_open_at_once_in_few_browsers() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let runs: Vec<_> = (0..12).map(|n| run(&format!("run {n}"))).collect();
    let here: Vec<_> = runs
        .iter()
        .map(|r| w.host.present(&r.holder.instance))
        .collect();
    let began = Instant::now();
    let all = futures::future::join_all(runs.iter().map(|r| w.turn(r))).await;
    println!("12 opened in {:?}", began.elapsed());
    let mut ids: Vec<_> = all.iter().map(|t| t.id().to_string()).collect();
    ids.sort();
    ids.dedup();
    assert_eq!(ids.len(), 12);
    assert!(w.host.running().shared <= 3, "{:?}", w.host.running());
    drop(all);
    let began = Instant::now();
    let turn = w.turn(&run("late")).await;
    println!("one more opened in {:?}", began.elapsed());
    drop((turn, here));
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_daemon_that_ends_leaves_its_sessions_to_the_next_one() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let me = run("one");
    let turn = w.turn(&me).await;
    let id = turn.id().to_string();
    w.sign_in(&turn).await;
    // A call that runs is told, and the next one is refused in words that say what happens.
    let ending = tokio::spawn({
        let host = w.host.clone();
        async move { host.stop().await }
    });
    let told = tokio::time::timeout(Duration::from_secs(5), turn.ended()).await;
    assert!(told.unwrap().text.contains("back in a moment"));
    drop(turn);
    ending.await.unwrap();
    assert!(w.host.turn(&me, None, true).await.is_err());
    w.host.store().flush();

    let next = host(w.data.path(), &w.settings, w.times);
    let turn = next.turn(&me, None, true).await.unwrap();
    assert_eq!(turn.id(), id);
    assert!(text(&turn).await.contains("Signed in as ada"));
    drop(turn);
    next.stop().await;
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_daemon_that_was_killed_leaves_every_login_behind() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let shop = Open {
        profile: Some("shop".into()),
        ..Open::default()
    };
    let (one, two) = (run("one"), run("two"));
    let turn = w.open(&one, Open::default()).await;
    w.sign_in(&turn).await;
    drop(turn);
    let turn = w.open(&two, shop).await;
    w.sign_in(&turn).await;
    drop(turn);
    settled().await;
    for pid in w.browsers() {
        signal(pid, "KILL");
    }
    // The one that is gone does nothing any more; the next one finds what it left.
    let next = host(w.data.path(), &w.settings, w.times);
    for who in [&one, &two] {
        let turn = next.turn(who, None, true).await.unwrap();
        assert!(
            turn.notes.iter().any(|n| n.contains("was started again")),
            "{:?}",
            turn.notes
        );
        assert!(text(&turn).await.contains("Signed in as ada"));
    }
    next.stop().await;
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn whoever_looks_is_told_what_happens() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let (_, open, mut events) = w.host.look().unwrap();
    assert!(open.is_empty());
    let me = run("one");
    let turn = w.turn(&me).await;
    w.go(&turn, "/pointer").await;
    turn.doing("browser_click", "Click button \"a\"");
    let mut cast = w
        .host
        .cast(turn.id(), 640, Duration::ZERO)
        .expect("its picture");
    let frame = tokio::time::timeout(Duration::from_secs(5), cast.next()).await;
    let frame = frame.expect("in time").expect("a frame");
    assert!(frame.jpeg.starts_with(&[0xff, 0xd8]) && frame.width > 0);
    let button = page::FindOptions {
        role: "switch".into(),
        ..page::FindOptions::default()
    };
    let found = turn.page().find(&button).await.unwrap().text();
    let r = found
        .split("[ref=")
        .nth(1)
        .and_then(|t| t.split(']').next())
        .unwrap();
    turn.page()
        .click(r, &page::ClickOptions::default())
        .await
        .unwrap();
    assert!(turn.aimed().is_some());
    let id = turn.id().to_string();
    drop((turn, cast));
    w.host.close(&me, None, false).await.unwrap();

    let mut seen = Vec::new();
    while let Ok(event) = events.try_recv() {
        seen.push(match event {
            Event::Browser(b) if b.starting => "starting",
            Event::Browser(b) if b.doing.is_some() => "doing",
            Event::Browser(_) => "open",
            Event::Pointer { .. } => "pointer",
            Event::Gone(gone) if gone == id => "gone",
            _ => "other",
        });
    }
    seen.dedup();
    assert_eq!(
        seen,
        ["starting", "open", "doing", "pointer", "open", "gone"]
    );
    w.end().await;
}
