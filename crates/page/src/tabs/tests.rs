//! Tabs on a fake browser with several targets, each with a session of its own.

use std::collections::BTreeMap;
use std::sync::Arc;
use std::time::Duration;

use cdp::fake::{Fake, Reply};
use parking_lot::Mutex;
use serde_json::json;
use tokio::time::Instant;

use super::{Lost, MAX_TABS, Tabs};
use crate::testing::browser;
use crate::{Kind, Saved, SavedTab};

/// The fake's targets: what each shows.
#[derive(Clone)]
pub(crate) struct Targets {
    pub(crate) fake: Fake,
    shown: Arc<Mutex<BTreeMap<String, String>>>,
    /// Targets that do not let themselves be attached.
    silent: Arc<Mutex<bool>>,
}

fn target(session: &str) -> &str {
    session.strip_prefix("S-").unwrap_or(session)
}

pub(crate) async fn tabs() -> (Targets, Tabs) {
    let (conn, fake) = browser();
    let all = Targets {
        fake: fake.clone(),
        shown: Arc::default(),
        silent: Arc::default(),
    };
    all.shown
        .lock()
        .insert("T0".into(), "https://shop.test/start".into());
    let silent = all.silent.clone();
    fake.on("Target.attachToTarget", move |call| {
        let target = call.params["targetId"].as_str().unwrap();
        if *silent.lock() && target != "T0" {
            return Reply::Nothing;
        }
        json!({"sessionId": format!("S-{target}")}).into()
    });
    fake.on(
        "Target.getTargetInfo",
        |_| json!({"targetInfo": {"browserContextId": "OWN"}}),
    );
    // Every tab's main frame is named like its target, as the browser does.
    fake.on("Page.getFrameTree", |call| {
        let frame = target(&call.session);
        json!({"frameTree": {"frame": {"id": frame, "loaderId": "L0", "url": "about:blank"}}})
    });
    let shown = all.shown.clone();
    fake.on("Page.getNavigationHistory", move |call| {
        let url = shown.lock().get(target(&call.session)).cloned();
        json!({"currentIndex": 0, "entries": [{"url": url.unwrap_or_default(), "title": "Fake"}]})
    });
    let shown = all.shown.clone();
    fake.on("Page.navigate", move |call| {
        let url = call.params["url"].as_str().unwrap().to_string();
        shown.lock().insert(target(&call.session).into(), url);
        json!({"frameId": target(&call.session)})
    });
    let made = all.clone();
    fake.on(
        "Target.createTarget",
        move |_| json!({"targetId": made.add("about:blank")}),
    );
    let closed = all.clone();
    fake.on("Target.closeTarget", move |call| {
        let target = call.params["targetId"].as_str().unwrap();
        closed.shown.lock().remove(target);
        closed.gone(target);
        json!({"success": true})
    });
    let tabs = Tabs::new(&conn, "T0", None).await.unwrap();
    (all, tabs)
}

impl Targets {
    fn add(&self, url: &str) -> String {
        static NEXT: std::sync::atomic::AtomicUsize = std::sync::atomic::AtomicUsize::new(1);
        let n = NEXT.fetch_add(1, std::sync::atomic::Ordering::Relaxed);
        let target = format!("T{n}");
        self.shown.lock().insert(target.clone(), url.into());
        self.created(&target, url, "");
        target
    }

    fn created(&self, target: &str, url: &str, subtype: &str) {
        self.fake.emit(
            "",
            "Target.targetCreated",
            json!({"targetInfo": {
                "targetId": target, "type": "page", "subtype": subtype, "url": url, "browserContextId": "OWN",
            }}),
        );
    }

    fn gone(&self, target: &str) {
        self.fake
            .emit("", "Target.targetDestroyed", json!({"targetId": target}));
    }
}

async fn until(what: impl Fn() -> bool) {
    let end = Instant::now() + Duration::from_secs(5);
    while !what() {
        assert!(Instant::now() < end, "it did not come");
        tokio::time::sleep(Duration::from_millis(2)).await;
    }
}

fn count(tabs: &Tabs) -> usize {
    tabs.0.state.lock().list.len()
}

/// `t1 https://…`, with a star on the selected one.
async fn listed(tabs: &Tabs) -> Vec<String> {
    let line = |t: super::Tab| {
        let star = if t.selected { "*" } else { "" };
        format!("{}{star} {}", t.id, t.url)
    };
    tabs.list().await.into_iter().map(line).collect()
}

#[tokio::test]
async fn a_pop_up_is_a_tab() {
    let (all, tabs) = tabs().await;
    let first = tabs.selected();
    all.add("https://shop.test/child");
    until(|| tabs.pages().len() == 2).await;
    assert_eq!(
        listed(&tabs).await,
        ["t1* https://shop.test/start", "t2 https://shop.test/child"]
    );
    assert_eq!(
        first.take_notices(),
        ["a new tab opened: t2 https://shop.test/child"]
    );
    tabs.select("t2").await.unwrap();
    let child = tabs.selected();
    assert_eq!(child.tab(), "t2");
    let number = child.number(&child.root(), 5, "button \"Go\"");
    assert_eq!(child.spell(number), "t2e1");
    let e = first.element("t2e1").err().unwrap();
    assert!(e.text.contains("from tab t2"), "{e}");

    assert_eq!(tabs.close("t2").await.unwrap(), "t1");
    assert!(child.is_gone() && tabs.selected().same(&first));
    assert!(all.shown.lock().len() == 1);
    let e = tabs.close("t1").await.unwrap_err();
    assert!(
        e.text.contains("only tab") && e.text.contains("browser_close"),
        "{e}"
    );
    let e = tabs.select("t2").await.unwrap_err();
    assert_eq!(e.kind, Kind::NotFound);
}

#[tokio::test]
async fn open_shows_an_address_in_a_tab_that_is_selected() {
    let (all, tabs) = tabs().await;
    let opened = tabs.open(Some("https://shop.test/two")).await.unwrap();
    assert_eq!(opened, ("t2".to_string(), None));
    assert_eq!(tabs.selected().tab(), "t2");
    assert_eq!(all.fake.calls_of("Target.activateTarget").len(), 1);
    // The browser's own word of the tab that was made here is no second one.
    assert_eq!(count(&tabs), 2);
}

#[tokio::test]
async fn a_storm_of_pop_ups_ends_at_the_limit() {
    let (all, tabs) = tabs().await;
    for _ in 0..30 {
        all.add("https://shop.test/ad");
    }
    until(|| all.shown.lock().len() == MAX_TABS).await;
    assert_eq!(count(&tabs), MAX_TABS);
    let e = tabs.open(None).await.unwrap_err();
    assert!(e.text.contains("at most 10"), "{e}");
    let lines = tabs.selected().take_notices();
    let closed: Vec<&String> = lines.iter().filter(|l| l.starts_with("closed ")).collect();
    assert_eq!(
        closed,
        ["closed 21 new tabs: a session has at most 10 tabs"]
    );
}

#[tokio::test]
async fn a_page_loaded_ahead_is_no_tab() {
    let (all, tabs) = tabs().await;
    all.created("P1", "https://shop.test/next", "prerender");
    all.add("https://shop.test/real");
    until(|| count(&tabs) == 2).await;
    tokio::time::sleep(Duration::from_millis(20)).await;
    assert_eq!(count(&tabs), 2);
}

#[tokio::test]
async fn a_tab_that_goes_falls_back_and_the_last_one_is_the_loss() {
    let (all, tabs) = tabs().await;
    let child = all.add("https://shop.test/p");
    until(|| tabs.pages().len() == 2).await;
    tabs.select("t2").await.unwrap();
    all.fake
        .emit("", "Target.targetCrashed", json!({"targetId": child}));
    until(|| tabs.selected().tab() == "t1").await;
    // The browser keeps the tab of a crashed page until it is closed.
    until(|| !all.shown.lock().contains_key(&child)).await;
    let lines = tabs.selected().take_notices();
    assert!(
        lines.contains(&"tab t2 crashed: back on t1".to_string()),
        "{lines:?}"
    );

    let lost = tokio::time::timeout(Duration::from_millis(20), tabs.lost()).await;
    assert!(lost.is_err());
    let page = tabs.selected();
    all.gone("T0");
    assert_eq!(tabs.lost().await, Lost::Closed);
    assert!(page.is_gone());
}

#[tokio::test]
async fn how_the_last_tab_went_is_told() {
    let (all, tabs) = tabs().await;
    let crash = json!({"targetId": "T0"});
    all.fake.emit("", "Target.targetCrashed", crash);
    assert_eq!(tabs.lost().await, Lost::Crashed);

    let (all, tabs) = self::tabs().await;
    let from = json!({"sessionId": "S-T0", "targetId": "T0"});
    all.fake.emit("", "Target.detachedFromTarget", from);
    assert_eq!(tabs.lost().await, Lost::Detached);

    let (all, tabs) = self::tabs().await;
    all.fake.hang_up();
    assert_eq!(tabs.lost().await, Lost::Browser);
}

#[tokio::test]
async fn a_tab_that_is_still_attaching_is_never_fallen_back_to() {
    let (all, tabs) = tabs().await;
    *all.silent.lock() = true;
    all.add("https://shop.test/never");
    until(|| count(&tabs) == 2).await;
    let e = tabs.close("t1").await.unwrap_err();
    assert_eq!(e.kind, Kind::Refused);
    all.gone("T0");
    assert_eq!(tabs.lost().await, Lost::Closed);
    assert_eq!(tabs.selected().tab(), "t1");
}

#[tokio::test]
async fn a_tab_that_opens_another_and_closes_is_followed_by_it() {
    let (all, tabs) = tabs().await;
    all.fake.on("Target.attachToTarget", |call| {
        // Long enough for the first tab to be gone by then.
        std::thread::sleep(Duration::from_millis(80));
        json!({"sessionId": format!("S-{}", call.params["targetId"].as_str().unwrap())})
    });
    all.add("https://shop.test/next");
    until(|| count(&tabs) == 2).await;
    all.gone("T0");
    until(|| tabs.selected().tab() == "t2").await;
    let lost = tokio::time::timeout(Duration::from_millis(50), tabs.lost()).await;
    assert!(lost.is_err(), "{lost:?}");
    assert_eq!(listed(&tabs).await, ["t2* https://shop.test/next"]);
    let lines = tabs.selected().take_notices().join("; ");
    assert!(
        lines.contains("tab t1 closed") && lines.contains("tab t2 is selected now"),
        "{lines}"
    );
    let child = tabs.selected().target().to_string();
    all.gone(&child);
    assert_eq!(tabs.lost().await, Lost::Closed);
}

#[tokio::test]
async fn a_pop_up_that_opens_with_a_dialog_is_a_tab() {
    let (all, tabs) = tabs().await;
    let answered = Arc::new(Mutex::new(false));
    let (fake, open) = (all.fake.clone(), answered.clone());
    all.fake.on("Page.enable", move |call| {
        if *open.lock() {
            return json!({}).into();
        }
        let dialog = json!({"message": "Hi", "type": "alert"});
        fake.emit(&call.session, "Page.javascriptDialogOpening", dialog);
        Reply::Nothing
    });
    let open = answered.clone();
    all.fake.on("Page.handleJavaScriptDialog", move |_| {
        *open.lock() = true;
        json!({})
    });
    tabs.selected().set_motion("reduced").await.unwrap();
    all.add("https://shop.test/hi");
    until(|| tabs.pages().len() == 2).await;
    let lines = tabs.selected().take_notices().join("; ");
    assert!(
        lines.contains(r#"tab t2 opened with a dialog, alert "Hi""#),
        "{lines}"
    );
    tabs.select("t2").await.unwrap();
    let child = tabs.selected();
    assert_eq!(child.dialog().unwrap().message, "Hi");
    child.answer_dialog(true, None).await.unwrap();
    let session = child.session().id().to_string();
    let calls = all.fake.calls();
    let set_up = |method: &str| {
        calls
            .iter()
            .any(|c| c.session == session && c.method == method)
    };
    assert!(set_up("Emulation.setDeviceMetricsOverride") && set_up("Network.enable"));
    until(|| child.motion() == "reduced").await;
}

#[tokio::test]
async fn a_tab_is_like_the_one_before_it() {
    let (_, tabs) = tabs().await;
    let first = tabs.selected();
    let light = |images, fonts| crate::Light {
        images,
        fonts,
        ..crate::Light::default()
    };
    first.set_motion("reduced").await.unwrap();
    first.set_light(&light(true, false)).await.unwrap();
    tabs.open(None).await.unwrap();
    let second = tabs.selected();
    assert_eq!(
        (second.motion(), second.light()),
        ("reduced", light(true, false))
    );
    second.set_motion("page").await.unwrap();
    second.set_light(&light(false, true)).await.unwrap();
    tabs.select("t1").await.unwrap();
    assert_eq!(
        (first.motion(), first.light()),
        ("page", light(false, true))
    );
}

#[tokio::test]
async fn pages_that_hang_are_asked_for_a_frame_together() {
    let (all, tabs) = tabs().await;
    for _ in 0..4 {
        tabs.open(None).await.unwrap();
    }
    all.fake.on("Page.getFrameTree", |call| match call.session.as_str() {
        "S-T0" => json!({"frameTree": {"frame": {"id": "T0"}, "childFrames": [{"frame": {"id": "KID"}}]}}).into(),
        _ => Reply::Nothing,
    });
    let began = Instant::now();
    assert!(tabs.has_frame("KID").await);
    assert!(
        began.elapsed() < Duration::from_millis(200),
        "it waited for the others"
    );
    assert!(!tabs.has_frame("OTHER").await);
    assert!(
        began.elapsed() < Duration::from_millis(700),
        "{:?}",
        began.elapsed()
    );
}

#[tokio::test]
async fn the_address_of_a_new_tab_is_masked_before_it_is_cut() {
    let (all, tabs) = tabs().await;
    tabs.0.book.hold("hunter2-secret");
    all.add(&format!(
        "https://shop.test/{}/hunter2-secret",
        "x".repeat(54)
    ));
    until(|| count(&tabs) == 2).await;
    let lines = tabs.selected().take_notices();
    assert!(
        lines[0].contains("/xxx") && !lines[0].contains("hun"),
        "{lines:?}"
    );
}

fn saved(id: &str, path: &str) -> SavedTab {
    SavedTab {
        id: id.into(),
        url: format!("https://shop.test/{path}"),
        ..SavedTab::default()
    }
}

#[tokio::test]
async fn tabs_come_back_in_their_order_with_their_ids() {
    let (_, tabs) = tabs().await;
    tabs.open(Some("https://shop.test/two")).await.unwrap();
    tabs.open(Some("https://shop.test/three")).await.unwrap();
    tabs.open(None).await.unwrap();
    tabs.selected().navigate("about:blank").await.unwrap();
    tabs.select("t2").await.unwrap();
    let kept = tabs.save(&Saved::default()).await;
    let ids: Vec<&str> = kept.tabs.iter().map(|t| t.id.as_str()).collect();
    assert_eq!((ids, kept.selected), (vec!["t1", "t2", "t3"], 1));
    let again: Saved = serde_json::from_value(serde_json::to_value(&kept).unwrap()).unwrap();
    assert_eq!(again, kept);

    let (all, tabs) = self::tabs().await;
    assert!(tabs.restore(&kept).await.is_empty());
    assert_eq!(
        listed(&tabs).await,
        [
            "t1 https://shop.test/start",
            "t2* https://shop.test/two",
            "t3 https://shop.test/three"
        ]
    );
    all.add("https://shop.test/later");
    until(|| count(&tabs) == 4).await;
    assert_eq!(tabs.list().await[3].id, "t4");
}

#[tokio::test]
async fn an_id_that_is_taken_is_not_given_twice() {
    let (all, tabs) = tabs().await;
    all.add("https://shop.test/early");
    until(|| tabs.pages().len() == 2).await;
    let kept = Saved {
        tabs: vec![saved("t1", "start"), saved("t2", "a"), saved("t7", "b")],
        selected: 0,
    };
    tabs.restore(&kept).await;
    let mut ids: Vec<String> = tabs.list().await.into_iter().map(|t| t.id).collect();
    ids.sort();
    assert_eq!(ids, ["t1", "t2", "t7", "t8"]);
}

#[tokio::test]
async fn a_tab_that_does_not_load_again_stays_and_is_told() {
    let (all, tabs) = tabs().await;
    all.fake.on(
        "Page.navigate",
        |_| json!({"frameId": "F", "loaderId": "L", "errorText": "net::ERR_CONNECTION_REFUSED"}),
    );
    let kept = Saved {
        tabs: vec![saved("t1", "start"), saved("t2", "two")],
        selected: 0,
    };
    let remarks = tabs.restore(&kept).await;
    assert_eq!((remarks.len(), count(&tabs)), (2, 2));
    assert!(remarks[1].contains("nothing listens there"), "{remarks:?}");
}

#[tokio::test]
async fn an_action_is_told_before_it_lands() {
    let (all, tabs) = tabs().await;
    let page = tabs.selected();
    page.number(&page.root(), 11, "button \"Go\"");
    all.fake
        .on("DOM.resolveNode", |_| json!({"object": {"objectId": "O"}}));
    all.fake.on("Runtime.callFunctionOn", |_| {
        json!({"result": {"value": {"state": "ok", "points": [[20, 30]], "box": [10, 20, 20, 20]}}})
    });
    let told: Arc<Mutex<Vec<String>>> = Arc::default();
    let (aims, fake) = (told.clone(), all.fake.clone());
    let watching = tabs.on_aim(move |aim| {
        let clicks = fake.calls_of("Input.dispatchMouseEvent").len();
        let line = format!(
            "{} {} {},{} {:?} {clicks}",
            aim.tab, aim.tool, aim.x, aim.y, aim.r#box
        );
        aims.lock().push(line);
    });
    page.click("e1", &crate::ClickOptions::default())
        .await
        .unwrap();
    assert_eq!(
        *told.lock(),
        ["t1 browser_click 20,30 [10.0, 20.0, 20.0, 20.0] 0"]
    );
    drop(watching);
    page.hover("e1", None).await.unwrap();
    assert_eq!(told.lock().len(), 1);
}
