use std::sync::Arc;
use std::time::Duration;

use parking_lot::Mutex;
use serde_json::{Value, json};
use tokio::sync::mpsc;

use crate::fake::{Fake, Reply};
use crate::{Error, Meter};

#[tokio::test]
async fn a_call_gets_its_own_answer() {
    let (conn, fake) = Fake::start();
    fake.on("Browser.getVersion", |_| json!({"product": "Chrome/1"}));
    fake.on(
        "Twice",
        |call| json!({"n": call.params["n"].as_i64().unwrap() * 2}),
    );
    let session = conn.session("S1");
    let browser = conn.browser();
    let (a, b, c) = tokio::join!(
        session.call::<Value>("Twice", json!({"n": 4})),
        browser.call::<Value>("Browser.getVersion", ()),
        session.call::<Value>("Twice", json!({"n": 21})),
    );
    assert_eq!(a.unwrap()["n"], 8);
    assert_eq!(b.unwrap()["product"], "Chrome/1");
    assert_eq!(c.unwrap()["n"], 42);
    let calls = fake.calls();
    assert!(
        calls
            .iter()
            .any(|c| c.method == "Twice" && c.session == "S1")
    );
    let version = calls.iter().find(|c| c.method == "Browser.getVersion");
    assert_eq!(version.unwrap().session, "");
}

#[tokio::test]
async fn a_refusal_names_the_method_and_what_the_browser_said() {
    let (conn, fake) = Fake::start();
    fake.on("DOM.focus", |_| Reply::Error("Element is not focusable"));
    let e = conn
        .browser()
        .tell("DOM.focus", json!({}))
        .await
        .unwrap_err();
    assert_eq!(e.to_string(), "DOM.focus: Element is not focusable");
    assert!(e.says("not focusable") && !e.is_lost());
}

#[tokio::test]
async fn a_browser_that_goes_away_fails_the_calls_that_wait_and_all_later_ones() {
    let (conn, fake) = Fake::start();
    fake.on("Hang", |_| Reply::Nothing);
    let browser = conn.browser();
    let waiting = tokio::spawn(async move { browser.tell("Hang", ()).await });
    while fake.calls_of("Hang").is_empty() {
        tokio::task::yield_now().await;
    }
    fake.hang_up();
    assert!(matches!(waiting.await.unwrap(), Err(Error::Closed)));
    conn.closed().await;
    let late = conn.browser().tell("Anything", ()).await;
    assert!(matches!(late, Err(Error::Closed)));
}

#[tokio::test]
async fn a_browser_that_hangs_ends_the_call_at_its_limit() {
    let (conn, fake) = Fake::start();
    fake.on("Hang", |_| Reply::Nothing);
    let e = conn
        .browser()
        .call_within::<Value>(Duration::from_millis(30), "Hang", ())
        .await
        .unwrap_err();
    assert!(matches!(e, Error::NoAnswer { .. }) && e.is_lost());
    // The connection is not hurt by an answer that never came.
    conn.browser().tell("Fine", ()).await.unwrap();
}

#[tokio::test]
async fn events_come_in_order_and_only_to_their_session() {
    let (conn, fake) = Fake::start();
    let (tx, mut rx) = mpsc::unbounded_channel();
    let session = conn.session("S1");
    session
        .on("Tick", move |e| {
            let _ = tx.send(e.read::<Value>().unwrap()["n"].as_i64().unwrap());
        })
        .keep();
    fake.emit("S1", "Unasked", json!({}));
    for n in 0..200 {
        fake.emit("S1", "Tick", json!({"n": n}));
        fake.emit("S2", "Tick", json!({"n": -1}));
    }
    for n in 0..200 {
        assert_eq!(rx.recv().await, Some(n));
    }
}

#[tokio::test]
async fn a_handler_may_call_the_browser_and_the_next_event_waits_for_it() {
    let (conn, fake) = Fake::start();
    fake.on("Slow", |_| {
        std::thread::sleep(Duration::from_millis(15));
        json!({})
    });
    let seen = Arc::new(Mutex::new(Vec::new()));
    let (done, mut finished) = mpsc::unbounded_channel();
    let session = conn.session("S1");
    let (caller, log) = (session.clone(), seen.clone());
    session
        .on_async("Tick", move |e| {
            let (caller, log, done) = (caller.clone(), log.clone(), done.clone());
            Box::pin(async move {
                let n = e.read::<Value>().unwrap()["n"].clone();
                log.lock().push(format!("begin {n}"));
                caller.tell("Slow", ()).await.unwrap();
                log.lock().push(format!("end {n}"));
                let _ = done.send(());
            })
        })
        .keep();
    fake.emit("S1", "Tick", json!({"n": 1}));
    fake.emit("S1", "Tick", json!({"n": 2}));
    finished.recv().await;
    finished.recv().await;
    assert_eq!(*seen.lock(), ["begin 1", "end 1", "begin 2", "end 2"]);
}

#[tokio::test]
async fn a_dropped_subscription_and_a_forgotten_session_hear_nothing() {
    let (conn, fake) = Fake::start();
    let (tx, mut rx) = mpsc::unbounded_channel();
    let session = conn.session("S1");
    let gone = tx.clone();
    drop(session.on("Tick", move |_| {
        let _ = gone.send("dropped");
    }));
    let kept = tx.clone();
    session
        .on("Tick", move |_| {
            let _ = kept.send("kept");
        })
        .keep();
    fake.emit("S1", "Tick", json!({}));
    assert_eq!(rx.recv().await, Some("kept"));
    conn.forget("S1");
    fake.emit("S1", "Tick", json!({}));
    // A call's answer comes after the event, so by then the event was looked at.
    conn.browser().tell("Fence", ()).await.unwrap();
    assert!(rx.try_recv().is_err());
}

#[tokio::test]
async fn a_large_answer_arrives_whole() {
    let (conn, fake) = Fake::start();
    let text = "ä\"\\".repeat(1_500_000);
    let sent = text.clone();
    fake.on("Large", move |_| json!({"text": sent}));
    let answer: Value = conn.browser().call("Large", ()).await.unwrap();
    assert_eq!(answer["text"].as_str().unwrap().len(), text.len());
}

#[tokio::test]
async fn the_meter_counts_the_time_spent_in_the_browser() {
    let (conn, fake) = Fake::start();
    fake.on("Slow", |_| {
        std::thread::sleep(Duration::from_millis(20));
        json!({})
    });
    let meter = Meter::default();
    let browser = conn.browser();
    meter
        .measure(async {
            browser.tell("Slow", ()).await.unwrap();
            browser.tell("Slow", ()).await.unwrap();
        })
        .await;
    browser.tell("Slow", ()).await.unwrap();
    assert_eq!(meter.calls(), 2);
    assert!(meter.waited() >= Duration::from_millis(40));
}
