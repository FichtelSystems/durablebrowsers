//! Logins on a real Chrome: what a session has when it comes back. Does nothing without
//! DURABLEBROWSERS_REAL_CHROME=1.

mod world;

use std::time::Duration;

use host::{Open, Times, Turn};
use store::Settings;
use world::{World, js, on, run, settled, text, until};

const STORED: &str = "localStorage.getItem('login')";

/// Opens the test site under its other name: another origin.
async fn elsewhere(w: &World, turn: &Turn) {
    let url = format!("{}/article", w.site.other_site());
    turn.page().navigate(&url).await.unwrap();
}

async fn sleep(w: &World) {
    let slept = w.host.close(&run("one"), None, true).await.unwrap();
    assert!(slept.asleep);
}

/// Chrome may write a cookie half a minute late, or at once: here it had not when it crashed.
fn forget_written(w: &World) {
    for profile in std::fs::read_dir(w.data.path().join("profiles")).unwrap() {
        let folder = profile.unwrap().path().join("Default");
        for file in ["Cookies", "Network/Cookies"] {
            let _ = std::fs::remove_file(folder.join(file));
            let _ = std::fs::remove_file(folder.join(format!("{file}-journal")));
        }
    }
}

/// What the store has of the login cookie of a session.
fn kept_user(w: &World, id: &str) -> Option<String> {
    let (kept, _) = w.host.store().kept(id).unwrap()?;
    let cookies = kept.logins["cookies"].as_array()?.clone();
    let user = cookies.into_iter().find(|c| c["name"] == "user")?;
    Some(user["value"].as_str()?.to_string())
}

#[tokio::test(flavor = "multi_thread")]
async fn a_login_in_local_storage_is_there_after_every_sleep_and_in_every_tab() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let me = run("one");
    let turn = w.turn(&me).await;
    w.go(&turn, "/article").await;
    js(&turn, "localStorage.setItem('login', 'first')").await;
    drop(turn);
    settled().await;
    let turn = w.turn(&me).await;
    elsewhere(&w, &turn).await;
    js(&turn, "localStorage.setItem('login', 'second')").await;
    // So that the second site is not in the tab that is selected.
    turn.tabs().open(None).await.unwrap();
    drop(turn);

    sleep(&w).await;
    let turn = w.turn(&me).await;
    assert_eq!(turn.page().tab(), "t2");
    turn.tabs().select("t1").await.unwrap();
    assert_eq!(js(&turn, STORED).await, "\"second\"", "not in its own tab");
    // What the page writes now is newer than what any tab brought along.
    js(&turn, "localStorage.setItem('login', 'third')").await;
    turn.tabs().select("t2").await.unwrap();
    elsewhere(&w, &turn).await;
    assert_eq!(js(&turn, STORED).await, "\"third\"", "old over new");
    drop(turn);
    settled().await;

    // The first site was not open since: it is still known.
    sleep(&w).await;
    let turn = w.turn(&me).await;
    w.go(&turn, "/article").await;
    assert_eq!(js(&turn, STORED).await, "\"first\"");
    drop(turn);
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_cookie_without_an_expiry_outlives_the_sleep_of_a_profile() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let me = run("one");
    let turn = w.open(&me, on("shop")).await;
    let id = turn.id().to_string();
    w.go(&turn, "/login/submit?user=ada&passing=1").await;
    js(&turn, "document.cookie = 'lasting=1; max-age=3600'").await;
    js(&turn, "localStorage.setItem('login', 'ada')").await;
    drop(turn);
    sleep(&w).await;
    // The rest Chrome has written: nothing of it is put over what it has.
    let (kept, _) = w.host.store().kept(&id).unwrap().unwrap();
    let cookies = kept.logins["cookies"].as_array().unwrap();
    let names: Vec<_> = cookies.iter().map(|c| &c["name"]).collect();
    assert_eq!(names, ["user"]);
    assert!(kept.logins["origins"].as_array().unwrap().is_empty());

    for again in ["slept", "closed"] {
        let turn = w.open(&me, on("shop")).await;
        assert_eq!(w.account(&turn).await, "ada", "{again}");
        assert!(js(&turn, "document.cookie").await.contains("lasting"));
        assert_eq!(js(&turn, STORED).await, "\"ada\"");
        drop(turn);
        settled().await;
        w.host.close(&me, None, false).await.unwrap();
    }
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_profile_whose_browser_crashed_has_its_login_after_a_sleep_and_a_close() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let me = run("one");
    for keep in [true, false] {
        let profile = format!("shop {keep}");
        let turn = w.open(&me, on(&profile)).await;
        w.sign_in(&turn).await;
        drop(turn);
        settled().await;
        w.crash().await;
        w.host.close(&me, None, keep).await.unwrap();
        forget_written(&w);
        let turn = w.open(&me, on(&profile)).await;
        assert_eq!(w.account(&turn).await, "ada", "asleep: {keep}");
        drop(turn);
        w.host.close(&me, None, false).await.unwrap();
    }
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_login_just_before_a_page_crashed_is_the_one_that_counts() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let me = run("one");
    for open in [Open::default(), on("shop")] {
        let turn = w.open(&me, open).await;
        w.sign_in(&turn).await;
        drop(turn);
        settled().await;
        let turn = w.turn(&me).await;
        w.go(&turn, "/login/submit?user=ada").await;
        turn.page().crash().await;
        until("the call is told", || turn.is_lost()).await;
        drop(turn);
        let turn = w.turn(&me).await;
        assert!(turn.notes[0].contains("crashed"), "{:?}", turn.notes);
        assert_eq!(w.account(&turn).await, "ada");
        drop(turn);
        w.host.close(&me, None, false).await.unwrap();
    }
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_token_that_an_idle_page_renews_is_kept() {
    let times = Times {
        renew: Duration::from_secs(1),
        ..Times::default()
    };
    let Some(w) = World::start(Settings::default(), times).await else {
        return;
    };
    let me = run("one");
    let turn = w.open(&me, on("shop")).await;
    let id = turn.id().to_string();
    w.sign_in(&turn).await;
    let later = "setTimeout(() => { document.cookie = 'user=ada; path=/; max-age=3600' }, 3000); 1";
    js(&turn, later).await;
    drop(turn);
    settled().await;
    assert_eq!(kept_user(&w, &id).as_deref(), Some("ada"));
    until("it is read again", || {
        kept_user(&w, &id).as_deref() == Some("ada")
    })
    .await;
    w.crash().await;
    let turn = w.turn(&me).await;
    assert_eq!(w.account(&turn).await, "ada");
    drop(turn);
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn an_odd_cookie_does_not_cost_the_others() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let me = run("one");
    let turn = w.turn(&me).await;
    w.sign_in(&turn).await;
    // A cookie without a name, and more than a file of an agent may have.
    let odd = "document.cookie = 'odd'; for (let i = 0; i < 2100; i++) localStorage.setItem('k' + i, 'v')";
    js(&turn, odd).await;
    assert!(js(&turn, "document.cookie").await.contains("odd"));
    drop(turn);
    sleep(&w).await;
    let turn = w.turn(&me).await;
    assert_eq!(turn.notes.len(), 1, "{:?}", turn.notes);
    assert_eq!(w.account(&turn).await, "ada");
    assert_eq!(js(&turn, "localStorage.length").await, "2100");
    drop(turn);
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_dialog_waits_for_its_answer() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let me = run("one");
    let turn = w.turn(&me).await;
    w.sign_in(&turn).await;
    js(&turn, "setTimeout(() => { alert('Saved') }, 100); 1").await;
    drop(turn);
    settled().await;
    let turn = w.turn(&me).await;
    let dialog = turn.page().dialog().expect("it is still open");
    assert_eq!(dialog.message, "Saved");
    let id = turn.id().to_string();
    let (kept, _) = w.host.store().kept(&id).unwrap().unwrap();
    assert!(kept.tabs[0].url.ends_with("/account"), "{:?}", kept.tabs);
    assert_eq!(kept_user(&w, &id).as_deref(), Some("ada"));
    drop(turn);
    // A sleep does not wait for the answer.
    sleep(&w).await;
    let turn = w.turn(&me).await;
    assert!(text(&turn).await.contains("Signed in as ada"));
    drop(turn);
    w.end().await;
}

#[tokio::test(flavor = "multi_thread")]
async fn a_tab_that_hangs_does_not_cost_the_logins() {
    let Some(w) = World::start(Settings::default(), Times::default()).await else {
        return;
    };
    let me = run("one");
    let turn = w.turn(&me).await;
    let id = turn.id().to_string();
    // On another site, so that its script holds up no other tab.
    elsewhere(&w, &turn).await;
    js(&turn, "setTimeout(() => { for (;;) {} }, 200); 1").await;
    let account = format!("{}/login/submit?user=ada", w.site.url());
    turn.tabs().open(Some(&account)).await.unwrap();
    js(&turn, "localStorage.setItem('login', 'ada')").await;
    drop(turn);
    until("its cookies are kept", || kept_user(&w, &id).is_some()).await;
    let (kept, _) = w.host.store().kept(&id).unwrap().unwrap();
    assert_eq!(kept.tabs.len(), 2);
    assert!(kept.logins["origins"].to_string().contains("ada"));
    w.crash().await;
    let turn = w.turn(&me).await;
    assert_eq!(w.account(&turn).await, "ada");
    drop(turn);
    w.end().await;
}
