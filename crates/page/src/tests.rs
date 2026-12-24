//! The core on the fake browser.

use std::time::Duration;

use cdp::fake::Reply;
use serde_json::json;

use crate::testing::{FRAME, TAB, browser, site};
use crate::{Kind, Page, Viewport};

#[tokio::test]
async fn an_attached_page_knows_its_address_without_the_login() {
    let site = site().await;
    let (url, title) = site.page.info().await.unwrap();
    assert_eq!(
        (url.as_str(), title.as_str()),
        ("https://site.example/a", "A page")
    );
    let metrics = site.fake.calls_of("Emulation.setDeviceMetricsOverride");
    assert_eq!(metrics[0]["width"], 1440);
}

#[tokio::test]
async fn navigate_returns_when_the_page_loaded() {
    let site = site().await;
    let fake = site.fake.clone();
    site.fake.on("Page.navigate", move |_| {
        let fake = fake.clone();
        std::thread::spawn(move || {
            std::thread::sleep(Duration::from_millis(20));
            for name in ["init", "load"] {
                fake.emit(
                    TAB,
                    "Page.lifecycleEvent",
                    json!({"frameId": FRAME, "loaderId": "L1", "name": name}),
                );
            }
        });
        json!({"frameId": FRAME, "loaderId": "L1"})
    });
    assert_eq!(site.page.navigate("https://a.example").await.unwrap(), None);
    // The same document: nothing loads, and nothing is waited for.
    site.fake.on("Page.navigate", |_| json!({"frameId": FRAME}));
    assert_eq!(
        site.page.navigate("https://a.example/#b").await.unwrap(),
        None
    );
}

#[tokio::test]
async fn a_failed_navigation_says_what_an_agent_can_do() {
    let site = site().await;
    let answer = |error: &'static str| move |_: &cdp::fake::Call| json!({"frameId": FRAME, "loaderId": "L", "errorText": error});
    site.fake
        .on("Page.navigate", answer("net::ERR_CONNECTION_REFUSED"));
    let e = site
        .page
        .navigate("http://u:p@localhost:3000/")
        .await
        .unwrap_err();
    assert_eq!(e.kind, Kind::NotFound);
    assert!(
        e.text
            .starts_with("could not open http://localhost:3000/: nothing listens there"),
        "{e}"
    );

    site.page
        .stopped("the daemon's own address is closed to pages");
    site.fake
        .on("Page.navigate", answer("net::ERR_BLOCKED_BY_CLIENT"));
    let e = site
        .page
        .navigate("http://127.0.0.1:4330/")
        .await
        .unwrap_err();
    assert_eq!(e.kind, Kind::Refused);
    assert!(
        e.text
            .ends_with("the daemon's own address is closed to pages"),
        "{e}"
    );
    assert!(site.page.take_notices().is_empty());
}

#[tokio::test]
async fn a_server_that_never_answers_is_given_up() {
    let site = site().await;
    site.fake.on("Page.navigate", |_| Reply::Nothing);
    let e = site
        .page
        .navigate("https://slow.example")
        .await
        .unwrap_err();
    assert_eq!(e.kind, Kind::TimedOut);
    assert_eq!(site.fake.calls_of("Page.stopLoading").len(), 1);
}

#[tokio::test]
async fn a_dialog_ends_what_waits_for_the_page() {
    let site = site().await;
    site.fake.on("Page.navigate", |_| Reply::Nothing);
    let page = site.page.clone();
    let going = tokio::spawn(async move { page.navigate("https://a.example").await });
    while site.fake.calls_of("Page.navigate").is_empty() {
        tokio::task::yield_now().await;
    }
    site.emit(
        "Page.javascriptDialogOpening",
        json!({"message": "Leave?\nReally", "type": "confirm", "url": "", "hasBrowserHandler": false}),
    );
    let e = going.await.unwrap().unwrap_err();
    assert_eq!(e.kind, Kind::Dialog);
    assert!(
        e.text.contains(r#"confirm "Leave? Really""#) && e.text.contains("browser_dialog"),
        "{e}"
    );
    assert!(site.page.no_dialog().is_err());

    let e = site.page.answer_dialog(true, Some("x")).await.unwrap_err();
    assert_eq!(e.kind, Kind::Argument);
    site.page.answer_dialog(true, None).await.unwrap();
    assert!(site.page.dialog().is_none());
    assert_eq!(
        site.fake.calls_of("Page.handleJavaScriptDialog"),
        [json!({"accept": true})]
    );
}

#[tokio::test]
async fn refs_live_as_long_as_their_document() {
    let site = site().await;
    let page = &site.page;
    let root = page.root();
    let one = page.number(&root, 11, "button \"One\"");
    assert_eq!(page.number(&root, 12, "button \"Two\""), 2);
    assert_eq!(page.number(&root, 11, "button \"One!\""), one);
    assert_eq!(page.spell(one), "e1");
    assert_eq!(page.element("e1").unwrap().what, "button \"One!\"");
    for (wrong, kind) in [
        ("12", Kind::Argument),
        ("e", Kind::Argument),
        ("xe1", Kind::Argument),
        ("t2e1", Kind::StaleRef),
        ("e9", Kind::StaleRef),
    ] {
        assert_eq!(page.element(wrong).err().unwrap().kind, kind, "{wrong}");
    }
    *page.0.tab.lock() = "t2".into();
    assert_eq!(page.spell(one), "t2e1");
    assert!(page.element("t2e1").is_ok() && page.element("e1").is_err());

    let epoch = page.ref_epoch();
    site.navigated("L1", "https://b.example/");
    site.settled().await;
    assert!(page.element("t2e1").is_err());
    assert_eq!(page.ref_epoch(), epoch + 1);
}

#[tokio::test]
async fn frames_of_other_processes_come_and_go_with_what_is_in_them() {
    let site = site().await;
    let attach = |on: &str, session: &str, frame: &str| {
        site.fake.emit(
            on,
            "Target.attachedToTarget",
            json!({"sessionId": session, "targetInfo": {"targetId": frame, "type": "iframe"}}),
        );
    };
    attach(TAB, "S1", "F1");
    site.settled().await;
    // The frame's own session is followed by now.
    attach("S1", "S2", "F2");
    while site.page.remote_session("F2").is_none() {
        tokio::task::yield_now().await;
    }
    assert_eq!(site.page.sessions().len(), 3);
    let inner = crate::frames::Frame {
        session: site.page.remote_session("F2").unwrap(),
        id: "F2".into(),
        parent: None,
        remote: true,
    };
    let number = site
        .page
        .number(&std::sync::Arc::new(inner), 5, "link \"In\"");
    let name = site.page.spell(number);
    assert!(site.page.element(&name).is_ok());
    site.emit("Target.detachedFromTarget", json!({"sessionId": "S1"}));
    site.settled().await;
    assert!(site.page.remote_session("F1").is_none() && site.page.remote_session("F2").is_none());
    assert!(site.page.element(&name).is_err());
}

#[tokio::test]
async fn what_happened_is_said_once() {
    let site = site().await;
    let page = &site.page;
    page.notice("a new tab opened: t2");
    for _ in 0..3 {
        page.notice_count("downloads", |n| format!("{n} downloads started"));
    }
    page.stopped("blocked.example is on the list of blocked hosts");
    page.stopped("blocked.example is on the list of blocked hosts");
    assert_eq!(
        page.take_notices(),
        [
            "a new tab opened: t2",
            "3 downloads started",
            "blocked.example is on the list of blocked hosts (2 requests)",
        ]
    );
    assert!(page.take_notices().is_empty());
}

#[tokio::test]
async fn a_tab_that_cannot_be_set_up_is_let_go() {
    let (conn, fake) = browser();
    fake.on("Page.enable", |_| {
        Reply::Error("Session with given id not found.")
    });
    let e = Page::attach(&conn, "TARGET").await.err().unwrap();
    assert_eq!(e.kind, Kind::Ended);
}

#[tokio::test]
async fn a_size_is_checked_and_kept() {
    let site = site().await;
    let phone = Viewport {
        width: 393,
        height: 852,
        scale: 3.0,
        touch: true,
        mobile: true,
        ..Viewport::default()
    };
    site.page.set_viewport(&phone).await.unwrap();
    assert_eq!(site.page.viewport(), phone);
    let e = site
        .page
        .set_viewport(&Viewport {
            width: 50,
            ..phone.clone()
        })
        .await
        .unwrap_err();
    assert_eq!(e.kind, Kind::Argument);
    assert_eq!(site.page.viewport(), phone);
}
