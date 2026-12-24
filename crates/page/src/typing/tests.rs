//! What is typed, and pressed key by key.

use std::sync::Arc;

use parking_lot::Mutex;
use serde_json::{Value, json};

use super::UNREAD;
use crate::Kind;
use crate::act::tests::{button, field, goes_at, leaves_at, own, state, until};
use crate::testing::TAB;

const READ: &str = "async function (settled)";

#[tokio::test]
async fn a_field_that_sends_itself_is_done_and_led_to_another_page() {
    for submit in [false, true] {
        let (site, script) = button(&[state("ok")]).await;
        field(&script, "", false, 0);
        // The first look is before the text is typed.
        let (fake, answers) = (site.fake.clone(), script.clone());
        let looks = Arc::new(Mutex::new(0));
        site.fake.on("Runtime.callFunctionOn", move |call| {
            if own(call).contains(READ) {
                *looks.lock() += 1;
                if *looks.lock() == 2 {
                    crate::testing::navigated(&fake, "L1", "https://site.example/in");
                    return cdp::fake::Reply::Error("Promise was collected");
                }
            }
            answers.answer(call)
        });
        let page = &site.page;
        let typed = page.type_text("e1", "123456", true, submit).await.unwrap();
        assert!(typed.acted.navigated, "{typed:?}");
        assert_eq!(typed.kept.is_some(), submit, "{typed:?}");
        let keys = site.fake.calls_of("Input.dispatchKeyEvent");
        assert!(keys.is_empty(), "Enter went to the next page");
    }
}

#[tokio::test]
async fn a_field_that_went_as_it_was_typed_into_is_told() {
    let (site, script) = button(&[state("ok")]).await;
    field(&script, "", false, 0);
    let (page, fake) = (site.page.clone(), site.fake.clone());
    // Before the text it is there.
    let (inner, script) = (Arc::new(site), Arc::new(script));
    let (at, by) = (inner.clone(), script.clone());
    fake.on("Input.insertText", move |_| {
        goes_at(&at, &by, READ);
        json!({})
    });
    let typed = page.type_text("e1", "x", true, false).await.unwrap();
    assert!(!typed.acted.navigated);
    assert_eq!(typed.kept.as_deref(), Some(UNREAD));

    // One that cannot be read before is an error: nothing was typed.
    leaves_at(&inner, &script, READ);
    let e = page.type_text("e1", "x", true, false).await.unwrap_err();
    assert_eq!(e.kind, Kind::Browser);
}

#[tokio::test]
async fn a_date_is_not_typed() {
    let (site, script) = button(&[state("ok")]).await;
    field(&script, "", false, 0);
    let holds = json!({"value": {"value": "", "rich": false, "type": "date", "password": false, "most": 0, "number": false, "focused": false}});
    script.says(READ, holds);
    let typed = site.page.type_text("e1", "24.12.2026", true, false).await;
    let e = typed.unwrap_err();
    assert_eq!(e.kind, Kind::Argument);
    assert!(
        e.text.contains(r#"browser_fill {"fields":[{"ref":"e1""#) && e.text.contains("yyyy-mm-dd"),
        "{e}"
    );
    assert!(site.fake.calls_of("Input.insertText").is_empty());
}

#[tokio::test]
async fn a_password_pressed_key_by_key_in_a_frame_of_another_site_is_masked() {
    let (site, script) = button(&[state("ok")]).await;
    let holds: Arc<Mutex<String>> = Arc::default();
    let (now, answers) = (holds.clone(), script.clone());
    site.fake.on("Runtime.callFunctionOn", move |call| {
        let there = call.session == "KID";
        if own(call).contains("let a = this.activeElement") {
            let object = if there { "PASSWORD" } else { "HOLDER" };
            return json!({"result": {"objectId": object}}).into();
        }
        if there && own(call).contains(READ) {
            let value = now.lock().clone();
            return json!({"result": {"value": {
                "value": value, "rich": false, "password": true, "most": 0, "number": false, "focused": true,
            }}})
            .into();
        }
        answers.answer(call)
    });
    site.fake.on("DOM.describeNode", |call| {
        match call.params["objectId"].as_str() {
            Some("HOLDER") => {
                json!({"node": {"backendNodeId": 5, "localName": "iframe", "frameId": "LOGIN"}})
            }
            _ => json!({"node": {"backendNodeId": 9, "localName": "input"}}),
        }
    });
    site.emit(
        "Target.attachedToTarget",
        json!({"sessionId": "KID", "targetInfo": {"targetId": "LOGIN", "type": "iframe"}}),
    );
    until(|| site.page.remote_session("LOGIN").is_some()).await;
    for (key, value) in [
        ("w", "w"),
        ("o", "wo"),
        ("r", "wor"),
        ("d", "word"),
        ("7", "word7"),
    ] {
        *holds.lock() = value.into();
        site.page.press(None, key).await.unwrap();
    }
    assert_eq!(site.page.scrub("a word of word7"), "a word of ••••");
    // What was typed as a whole stays masked when a key changes it.
    site.page.book().hold("word7");
    *holds.lock() = "word".into();
    site.page.press(None, "Backspace").await.unwrap();
    assert_eq!(site.page.scrub("word7, word"), "••••, ••••");
    let sent: Vec<Value> = site.fake.calls_of("Input.dispatchKeyEvent");
    assert_eq!(sent.len(), 12);
    assert!(site.fake.calls().iter().any(|c| c.session == TAB));
}
