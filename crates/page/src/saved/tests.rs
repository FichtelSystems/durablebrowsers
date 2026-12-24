use std::time::Duration;

use super::{MAX_STORAGE, Saved, SavedTab, fitting, number, storage_script};
use crate::tabs::tests::tabs;
use cdp::fake::Reply;
use serde_json::json;

fn pair(key: &str, value: &str) -> (String, String) {
    (key.into(), value.into())
}

#[test]
fn the_largest_values_are_left_out_and_the_rest_keep_their_order() {
    let big = "x".repeat(MAX_STORAGE);
    let items = vec![
        pair("a", "1"),
        pair("cache", &big),
        pair("b", "2"),
        pair("more", &big[..MAX_STORAGE / 2]),
    ];
    let (kept, unkept) = fitting(items, MAX_STORAGE);
    let keys: Vec<&str> = kept.iter().map(|(k, _)| k.as_str()).collect();
    assert_eq!((keys, unkept), (vec!["a", "b", "more"], 1));
}

#[test]
fn a_value_stays_data_in_the_script() {
    let tab = SavedTab {
        origin: "https://a.test".into(),
        storage: vec![pair("k", "\"); alert(1); (\"")],
        ..SavedTab::default()
    };
    let script = storage_script(&tab, Duration::from_millis(5));
    assert!(
        script.contains(r#"[["k","\"); alert(1); (\""]]"#),
        "{script}"
    );
    assert!(script.ends_with(", 5)"));
}

#[test]
fn an_id_is_a_number_as_it_is_given() {
    for (id, want) in [
        ("t1", Some(1)),
        ("t9999", Some(9999)),
        ("t0", None),
        ("t01", None),
        ("t+1", None),
        ("x1", None),
        ("", None),
    ] {
        assert_eq!(number(id), want, "{id}");
    }
}

#[tokio::test]
async fn an_address_is_saved_without_the_part_that_holds_a_stored_secret() {
    let (_all, tabs) = tabs().await;
    tabs.0.book.hold_stored("Zq8Kp2Wm");
    let page = tabs.selected();
    for (url, want) in [
        ("https://a.test/in?p=1#x", "https://a.test/in?p=1#x"),
        ("https://a.test/in?p=Zq8Kp2Wm&q=1", "https://a.test/in"),
        ("https://a.test/in/Zq8Kp2Wm?q=1", "https://a.test"),
        ("data:text/html,Zq8Kp2Wm", ""),
    ] {
        assert_eq!(page.unstored(url.into()), want);
    }
}

#[tokio::test]
async fn what_is_used_again_is_saved_as_it_is_and_no_stored_secret() {
    let (all, tabs) = tabs().await;
    let book = &tabs.0.book;
    // A short password is a part of the address and of a value.
    book.hold("start");
    book.hold_stored("Zq8 Kp2Wm");
    all.fake.on("Runtime.evaluate", |_| {
        json!({"result": {"value": {"x": 0, "y": 0, "origin": "https://shop.test", "items": [
            ["step", "started"], ["login", "{\"p\":\"Zq8%20Kp2Wm\"}"], ["Zq8 Kp2Wm", "1"],
        ]}}})
    });
    let saved = tabs.save(&Saved::default()).await;
    let tab = &saved.tabs[0];
    assert_eq!(tab.url, "https://shop.test/start");
    assert_eq!(tab.storage, [pair("step", "started")]);
    assert_eq!(tab.unkept, 2);
    let remarks = tabs.restore(&saved).await;
    assert!(
        remarks[0].contains("••••") && remarks[0].contains("2 values"),
        "{remarks:?}"
    );
    assert_eq!(
        all.fake.calls_of("Page.navigate")[0]["url"],
        "https://shop.test/start"
    );
}

#[tokio::test]
async fn a_dialog_stays_open_and_what_was_known_of_its_tab_stays_too() {
    let (all, tabs) = tabs().await;
    all.fake.on("Runtime.evaluate", |_| {
        json!({"result": {"value": {"x": 0, "y": 7, "origin": "https://shop.test", "items": [["token", "abc"]]}}})
    });
    let known = tabs.save(&Saved::default()).await;
    all.fake.on("Runtime.evaluate", |_| Reply::Nothing);
    // One that hangs, and one that also says nothing of its address.
    assert_eq!(tabs.save(&known).await, known);
    all.fake.on("Page.getNavigationHistory", |_| Reply::Nothing);
    assert_eq!(tabs.save(&known).await, known);

    all.fake.emit(
        "S-T0",
        "Page.javascriptDialogOpening",
        json!({"type": "confirm", "message": "Sure?", "url": "https://shop.test/"}),
    );
    while tabs.selected().dialog().is_none() {
        tokio::time::sleep(Duration::from_millis(2)).await;
    }
    assert_eq!(tabs.save(&known).await, known);
    let answered = || all.fake.calls_of("Page.handleJavaScriptDialog").len();
    assert_eq!(answered(), 0);
    tabs.release_dialogs().await;
    assert_eq!(answered(), 1);
}

#[tokio::test]
async fn a_tab_keeps_its_place_and_its_storage() {
    let (all, tabs) = tabs().await;
    all.fake.on("Runtime.evaluate", |_| {
        json!({"result": {"value": {"x": 0, "y": 1234.5, "origin": "https://shop.test", "items": [["token", "abc"]]}}})
    });
    let saved = tabs.save(&Saved::default()).await;
    let tab = &saved.tabs[0];
    assert_eq!(
        (tab.scroll_y, tab.origin.as_str()),
        (1234.5, "https://shop.test")
    );
    assert_eq!(tab.storage, [pair("token", "abc")]);

    all.fake.on(
        "Page.addScriptToEvaluateOnNewDocument",
        |_| json!({"identifier": "7"}),
    );
    assert!(tabs.restore(&saved).await.is_empty());
    let methods: Vec<String> = all.fake.calls().into_iter().map(|c| c.method).collect();
    let at = |method: &str| methods.iter().rposition(|m| m == method).unwrap();
    let (added, went) = (
        at("Page.addScriptToEvaluateOnNewDocument"),
        at("Page.navigate"),
    );
    let removed = at("Page.removeScriptToEvaluateOnNewDocument");
    assert!(added < went && went < removed && removed < at("Runtime.evaluate"));
}
