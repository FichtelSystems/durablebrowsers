//! Actions on the fake browser: a page of scripted elements that answers our own functions.

use std::collections::VecDeque;
use std::sync::Arc;
use std::time::Duration;

use cdp::fake::{Call, Reply};
use parking_lot::Mutex;
use serde_json::{Value, json};
use tokio::time::Instant;

use super::LIMIT;
use crate::testing::{Site, TAB, navigated, site};
use crate::{Button, ClickOptions, Drag, Kind, Modifier, Page, Point};

/// What the page answers to our functions, told apart by a word of theirs.
#[derive(Clone, Default)]
pub(crate) struct Script {
    /// What the looks find, one after the other; the last one stays.
    looks: Arc<Mutex<VecDeque<Value>>>,
    /// The answer of any other function by a word in it.
    answers: Arc<Mutex<Vec<(&'static str, Value)>>>,
}

impl Script {
    pub(crate) fn answer(&self, call: &Call) -> Reply {
        let own = own(call);
        for (word, answer) in self.answers.lock().iter() {
            if own.contains(word) {
                return json!({"result": answer}).into();
            }
        }
        if own.contains("async function (need, at, many)") {
            let mut looks = self.looks.lock();
            let look = if looks.len() > 1 {
                looks.pop_front()
            } else {
                looks.front().cloned()
            };
            return json!({"result": {"value": look}}).into();
        }
        json!({"result": {"value": null}}).into()
    }

    pub(crate) fn says(&self, word: &'static str, answer: Value) {
        self.answers.lock().insert(0, (word, answer));
    }
}

/// The function that a call runs, behind what all of ours share.
pub(crate) fn own(call: &Call) -> &str {
    let function = call.params["functionDeclaration"].as_str().unwrap();
    &function[function.rfind("\nreturn (").unwrap_or(0)..]
}

/// From now on the page loads another one as a function with this word runs, which so has no answer.
pub(crate) fn leaves_at(site: &Site, script: &Script, word: &'static str) {
    let (fake, answers) = (site.fake.clone(), script.clone());
    site.fake.on("Runtime.callFunctionOn", move |call| {
        if own(call).contains(word) {
            navigated(&fake, "L1", "https://site.example/next");
            return Reply::Error("Cannot find context with specified id");
        }
        answers.answer(call)
    });
}

/// From now on the element is out of the page as a function with this word runs.
pub(crate) fn goes_at(site: &Site, script: &Script, word: &'static str) {
    let answers = script.clone();
    site.fake.on("Runtime.callFunctionOn", move |call| {
        if own(call).contains(word) {
            return Reply::Error("Cannot find context with specified id");
        }
        answers.answer(call)
    });
}

pub(crate) fn state(state: &str) -> Value {
    json!({"state": state, "points": [[20.0, 30.0]], "box": [10.0, 20.0, 20.0, 20.0]})
}

/// A page with a button `e1`, whose looks find `looks`.
pub(crate) async fn button(looks: &[Value]) -> (Site, Script) {
    let site = site().await;
    let script = Script::default();
    script.looks.lock().extend(looks.iter().cloned());
    let answers = script.clone();
    site.fake
        .on("Runtime.callFunctionOn", move |call| answers.answer(call));
    site.fake
        .on("DOM.resolveNode", |_| json!({"object": {"objectId": "O"}}));
    site.fake
        .on("DOM.describeNode", |call| match call.params["objectId"].as_str() {
            Some("DIALOG") => json!({"node": {"backendNodeId": 41}}),
            Some("CLOSE") => json!({"node": {"backendNodeId": 42}}),
            Some("VEIL") => json!({"node": {"backendNodeId": 43, "localName": "div", "attributes": ["class", "veil", "style", "x"]}}),
            _ => json!({"node": {"backendNodeId": 11}}),
        });
    site.fake.on("Accessibility.getPartialAXTree", |call| {
        let node = call.params["backendNodeId"].as_i64().unwrap();
        let (role, name) = match node {
            41 => ("dialog", "Cookies"),
            42 => ("button", "Accept"),
            43 => ("generic", ""),
            _ => ("button", "Go"),
        };
        json!({"nodes": [{"backendDOMNodeId": node, "role": {"value": role}, "name": {"value": name}}]})
    });
    site.fake.on(
        "Runtime.evaluate",
        |_| json!({"result": {"objectId": "DOC"}}),
    );
    site.page.number(&site.page.root(), 11, "button \"Go\"");
    (site, script)
}

pub(crate) fn mouse(site: &Site) -> Vec<String> {
    let calls = site.fake.calls_of("Input.dispatchMouseEvent");
    let line = |c: &Value| {
        format!(
            "{} {},{} {} {}",
            c["type"].as_str().unwrap(),
            c["x"],
            c["y"],
            c["button"].as_str().unwrap_or("-"),
            c["modifiers"]
        )
    };
    calls.iter().map(line).collect()
}

pub(crate) async fn until(what: impl Fn() -> bool) {
    let end = Instant::now() + Duration::from_secs(5);
    while !what() {
        assert!(Instant::now() < end, "it did not come");
        tokio::time::sleep(Duration::from_millis(2)).await;
    }
}

#[tokio::test]
async fn a_click_waits_until_the_element_is_ready() {
    let looks = ["hidden", "moving", "disabled", "covered", "ok"].map(state);
    let (site, _) = button(&looks).await;
    let acted = site.page.click("e1", &ClickOptions::default()).await;
    assert_eq!(acted.unwrap().what, "button \"Go\"");
    assert_eq!(
        mouse(&site),
        [
            "mouseMoved 20.0,30.0 - 0",
            "mousePressed 20.0,30.0 left 0",
            "mouseReleased 20.0,30.0 left 0"
        ]
    );
}

#[tokio::test]
async fn a_click_has_a_button_a_count_and_keys() {
    let (site, _) = button(&[state("ok")]).await;
    let o = ClickOptions {
        button: Button::Right,
        double: true,
        modifiers: vec![Modifier::Control, Modifier::Shift],
        ..ClickOptions::default()
    };
    site.page.click("e1", &o).await.unwrap();
    let calls = site.fake.calls_of("Input.dispatchMouseEvent");
    let counts: Vec<&Value> = calls.iter().map(|c| &c["clickCount"]).collect();
    assert_eq!(json!(counts), json!([null, 1, 1, 2, 2]));
    assert!(calls.iter().all(|c| c["modifiers"] == 10));
    assert!("back".parse::<Button>().is_err() && "Hyper".parse::<Modifier>().is_err());
}

#[tokio::test]
async fn an_element_that_is_not_ready_in_time_has_its_kind_and_a_way_on() {
    for (found, kind, says) in [
        ("hidden", Kind::Hidden, "e1 (button \"Go\") is not visible"),
        ("outside", Kind::Hidden, "could not be scrolled into view"),
        ("disabled", Kind::Disabled, "is disabled"),
        ("untouchable", Kind::Disabled, "pointer-events: none"),
        ("moving", Kind::Moving, "browser_press {\"ref\":\"e1\""),
        ("covered", Kind::Covered, "covered by another element"),
        ("", Kind::TimedOut, "browser_wait"),
    ] {
        let (site, _) = button(&[state(found)]).await;
        let e = site
            .page
            .click("e1", &ClickOptions::default())
            .await
            .unwrap_err();
        assert_eq!(e.kind, kind, "{found}: {e}");
        assert!(e.text.contains(says), "{found}: {e}");
        assert!(mouse(&site).is_empty(), "{found}");
    }
}

#[tokio::test]
async fn what_covers_an_element_is_named_with_what_closes_it() {
    let (site, script) = button(&[state("covered")]).await;
    script.says("dialog:modal", json!({"objectId": "DIALOG"}));
    script.says("const words", json!({"objectId": "CLOSE"}));
    let click = || async { site.page.click("e1", &ClickOptions::default()).await };
    let e = click().await.unwrap_err();
    assert_eq!(
        e.text,
        r#"e1 (button "Go") is covered by dialog "Cookies" [ref=e2]: close it first with button "Accept" [ref=e3], browser_click {"ref":"e3"}"#
    );
    assert_eq!(site.page.element("e2").unwrap().node, 41);
    script.says("const words", json!({"value": null}));
    let e = click().await.unwrap_err();
    assert!(e.text.ends_with(r#"browser_press {"key":"Escape"}"#), "{e}");
    script.says("dialog:modal", json!({"objectId": "VEIL"}));
    let e = click().await.unwrap_err();
    assert!(
        e.text
            .contains(r#"covered by <div class="veil">, which has no name"#),
        "{e}"
    );
}

#[tokio::test]
async fn an_element_that_was_replaced_is_found_by_its_role_and_name() {
    let (site, _) = button(&[state("gone"), state("ok")]).await;
    let node = |id: i64| json!({"backendDOMNodeId": id, "role": {"value": "button"}, "name": {"value": "Go"}});
    let found = Arc::new(Mutex::new(json!({"nodes": [node(12)]})));
    let answers = found.clone();
    site.fake
        .on("Accessibility.queryAXTree", move |_| answers.lock().clone());
    let acted = site
        .page
        .click("e1", &ClickOptions::default())
        .await
        .unwrap();
    assert!(acted.again && acted.to_string().contains("replaced it"));
    assert_eq!(site.page.element("e1").unwrap().node, 12);

    // Two that are equal are none.
    let (site, _) = button(&[state("gone")]).await;
    site.fake.on(
        "Accessibility.queryAXTree",
        move |_| json!({"nodes": [node(12), node(13)]}),
    );
    let e = site.page.click("e1", &ClickOptions::default()).await;
    let e = e.unwrap_err();
    assert_eq!(e.kind, Kind::StaleRef);
    assert!(e.text.contains("take a new snapshot"), "{e}");
}

#[tokio::test]
async fn another_equal_element_is_never_taken_for_the_one_that_went() {
    // The one that is left has a ref of its own.
    let (site, _) = button(&[state("gone")]).await;
    site.page.number(&site.page.root(), 12, "button \"Go\"");
    let left = Arc::new(Mutex::new(12));
    let answers = left.clone();
    site.fake.on("Accessibility.queryAXTree", move |_| {
        json!({"nodes": [{"backendDOMNodeId": *answers.lock(), "role": {"value": "button"}, "name": {"value": "Go"}}]})
    });
    let click = || async { site.page.click("e1", &ClickOptions::default()).await };
    let e = click().await.unwrap_err();
    assert_eq!(e.kind, Kind::StaleRef);
    assert!(e.text.contains("e2 is called the same"), "{e}");
    // The page drew what is left anew: which of the two it was cannot be told.
    *left.lock() = 13;
    let e = click().await.unwrap_err();
    assert_eq!(e.kind, Kind::StaleRef);
    assert!(e.text.contains("take a new snapshot"), "{e}");
    assert!(mouse(&site).is_empty());
}

#[tokio::test]
async fn a_point_outside_the_box_is_refused_at_once() {
    let (site, _) = button(&[state("beside")]).await;
    let o = ClickOptions {
        at: Some(Point { x: 40.0, y: 1.0 }),
        ..ClickOptions::default()
    };
    let e = site.page.click("e1", &o).await.unwrap_err();
    assert_eq!(e.kind, Kind::Argument);
    assert!(e.text.contains("whose box is 20 x 20 px"), "{e}");
}

#[tokio::test]
async fn an_action_has_one_limit_also_on_a_page_that_hangs() {
    let (site, _) = button(&[state("ok")]).await;
    site.fake.on("Runtime.callFunctionOn", |_| Reply::Nothing);
    let began = Instant::now();
    let e = site.page.click("e1", &ClickOptions::default()).await;
    assert_eq!(e.unwrap_err().kind, Kind::TimedOut);
    assert!(began.elapsed() < LIMIT + Duration::from_secs(3));
    let o = Drag {
        from: "e1".into(),
        to: Some("e1".into()),
        ..Drag::default()
    };
    assert_eq!(site.page.drag(&o).await.unwrap_err().kind, Kind::TimedOut);
}

fn open_dialog(site: &Site) {
    site.emit(
        "Page.javascriptDialogOpening",
        json!({"message": "Hi", "type": "alert"}),
    );
}

#[tokio::test]
async fn a_dialog_ends_what_waits_and_is_the_effect_of_what_landed() {
    // Before the click could land it is an error.
    let (site, _) = button(&[state("hidden")]).await;
    let page = site.page.clone();
    let click = |page: Page| async move { page.click("e1", &ClickOptions::default()).await };
    let clicking = tokio::spawn(click(page.clone()));
    tokio::time::sleep(Duration::from_millis(20)).await;
    open_dialog(&site);
    let e = clicking.await.unwrap().unwrap_err();
    assert_eq!(e.kind, Kind::Dialog);
    let e = click(page).await.unwrap_err();
    assert!(e.text.contains("browser_dialog"), "{e}");

    // A click that opened it was a click.
    let (site, _) = button(&[state("ok")]).await;
    let fake = site.fake.clone();
    site.fake.on("Input.dispatchMouseEvent", move |call| {
        if call.params["type"] != "mouseReleased" {
            return json!({}).into();
        }
        fake.emit(
            TAB,
            "Page.javascriptDialogOpening",
            json!({"message": "Hi", "type": "alert"}),
        );
        Reply::Nothing
    });
    let acted = click(site.page.clone()).await.unwrap();
    assert!(!acted.navigated && site.page.dialog().is_some());
}

#[tokio::test]
async fn what_is_held_is_let_go_when_an_action_is_dropped() {
    let (site, _) = button(&[state("ok")]).await;
    site.fake.on(
        "Input.dispatchMouseEvent",
        |call| match call.params["type"].as_str() {
            Some("mousePressed") => Reply::Nothing,
            _ => json!({}).into(),
        },
    );
    let page = site.page.clone();
    let clicking = tokio::spawn(async move { page.click("e1", &ClickOptions::default()).await });
    until(|| mouse(&site).len() == 2).await;
    clicking.abort();
    until(|| {
        mouse(&site)
            .last()
            .unwrap()
            .starts_with("mouseReleased 20.0,30.0 left")
    })
    .await;

    site.fake.on("Input.dispatchKeyEvent", |call| {
        match call.params["key"].as_str() {
            Some("k") => Reply::Nothing,
            _ => json!({}).into(),
        }
    });
    let keys = || {
        let calls = site.fake.calls_of("Input.dispatchKeyEvent");
        let line = |c: &Value| format!("{} {} {}", c["type"], c["key"], c["modifiers"]);
        calls.iter().map(line).collect::<Vec<_>>()
    };
    let page = site.page.clone();
    let pressing = tokio::spawn(async move { page.press(None, "Control+Alt+k").await });
    until(|| keys().len() == 3).await;
    pressing.abort();
    until(|| keys().len() == 6).await;
    assert_eq!(
        keys()[3..],
        [
            r#""keyUp" "k" 3"#,
            r#""keyUp" "Alt" 2"#,
            r#""keyUp" "Control" 0"#
        ]
    );
}

#[tokio::test]
async fn the_release_waits_for_the_dialog_that_the_press_opened() {
    let (site, _) = button(&[state("ok")]).await;
    let fake = site.fake.clone();
    site.fake.on("Input.dispatchMouseEvent", move |call| {
        if call.params["type"] == "mousePressed" {
            fake.emit(
                TAB,
                "Page.javascriptDialogOpening",
                json!({"message": "Hi", "type": "alert"}),
            );
            return Reply::Nothing;
        }
        json!({}).into()
    });
    site.page
        .click("e1", &ClickOptions::default())
        .await
        .unwrap();
    tokio::time::sleep(Duration::from_millis(50)).await;
    assert_eq!(mouse(&site).len(), 2);
    site.page.answer_dialog(true, None).await.unwrap();
    until(|| mouse(&site).len() == 3).await;
}

#[tokio::test]
async fn a_chord_presses_its_modifiers_in_order_and_back() {
    let (site, script) = button(&[state("ok")]).await;
    script.says("const takes", json!({"objectId": "O"}));
    let acted = site
        .page
        .press(Some("e1"), "Control+Shift+k")
        .await
        .unwrap();
    assert_eq!(acted.what, "Control+Shift+K in button \"Go\"");
    let calls = site.fake.calls_of("Input.dispatchKeyEvent");
    let line = |c: &Value| format!("{} {} {}", c["type"], c["key"], c["modifiers"]);
    assert_eq!(
        calls.iter().map(line).collect::<Vec<_>>(),
        [
            r#""rawKeyDown" "Control" 2"#,
            r#""rawKeyDown" "Shift" 10"#,
            r#""rawKeyDown" "K" 10"#,
            r#""keyUp" "K" 10"#,
            r#""keyUp" "Shift" 2"#,
            r#""keyUp" "Control" 0"#
        ]
    );
    script.says("const takes", json!({"value": null}));
    let e = site.page.press(Some("e1"), "Enter").await.unwrap_err();
    assert_eq!(e.kind, Kind::Argument);
    assert!(e.text.contains("cannot take the focus"), "{e}");
}

/// A text field that holds `value` once something was typed.
pub(crate) fn field(script: &Script, value: &str, password: bool, most: usize) {
    script.says("const real", json!({"objectId": "O"}));
    script.says(
        "async function (settled)",
        json!({"value": {"value": value, "rich": false, "password": password, "most": most, "number": false, "focused": false}}),
    );
}

#[tokio::test]
async fn typing_reads_back_what_the_field_holds() {
    let (site, script) = button(&[state("ok")]).await;
    let typed = |text: &'static str| {
        let page = site.page.clone();
        async move { page.type_text("e1", text, true, false).await.unwrap() }
    };
    field(&script, "shoes", false, 0);
    let done = typed("shoes").await;
    assert_eq!((done.masked, done.kept), (false, None));
    let texts = site.fake.calls_of("Input.insertText");
    assert_eq!(texts, [json!({"text": "shoes"})]);

    field(&script, "+49 151", false, 0);
    let kept = typed("0151").await.kept.unwrap();
    assert_eq!(kept, r#"the page made "+49 151" of it"#);
    field(&script, "12345", false, 5);
    let kept = typed("1234567").await.kept.unwrap();
    assert_eq!(kept, "the field takes at most 5 characters: 7 were given");

    field(&script, "hunter2", true, 0);
    let done = typed("hunter2!").await;
    assert!(done.masked);
    let kept = done.kept.unwrap();
    assert!(!kept.contains("hunter"), "{kept}");
    assert_eq!(site.page.scrub("it is hunter2!"), "it is ••••");
}

#[tokio::test]
async fn enter_is_pressed_behind_the_text() {
    let (site, script) = button(&[state("ok")]).await;
    field(&script, "shoes", false, 0);
    site.page
        .type_text("e1", "shoes", true, true)
        .await
        .unwrap();
    let keys = site.fake.calls_of("Input.dispatchKeyEvent");
    assert_eq!(
        (&keys[0]["key"], &keys[0]["text"]),
        (&json!("Enter"), &json!("\r"))
    );
}
