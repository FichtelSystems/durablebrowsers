use std::time::Duration;

use cdp::fake::{Call, Reply};
use serde_json::{Value, json};

use super::*;
use crate::testing::{Site, site};

const SECOND: Duration = Duration::from_secs(1);

/// A page whose scripts answer from a function on their text.
async fn scripts(answer: impl Fn(&str) -> Reply + Send + Sync + 'static) -> Site {
    let site = site().await;
    site.fake.on("Runtime.evaluate", move |call: &Call| {
        answer(call.params["expression"].as_str().unwrap())
    });
    site
}

fn syntax(message: &str) -> Reply {
    json!({"result": {}, "exceptionDetails": {"text": "Uncaught", "lineNumber": 1, "scriptId": "1", "exception":
        {"type": "object", "subtype": "error", "className": "SyntaxError", "description": format!("SyntaxError: {message}")}}})
    .into()
}

fn number(value: i64) -> Reply {
    json!({"result": {"type": "number", "value": value}}).into()
}

#[tokio::test]
async fn plain_values_are_json() {
    let site = scripts(|script| {
        let result = match script {
            "string" => json!({"type": "string", "value": "Shop \"1\""}),
            "nothing" => json!({"type": "undefined"}),
            "null" => json!({"type": "object", "subtype": "null", "value": null}),
            "nan" => json!({"type": "number", "unserializableValue": "NaN"}),
            _ => json!({"type": "boolean", "value": true}),
        };
        json!({"result": result}).into()
    })
    .await;
    for (script, text) in [
        ("string", r#""Shop \"1\"""#),
        ("nothing", "undefined"),
        ("null", "null"),
        ("nan", "NaN"),
        ("yes", "true"),
    ] {
        let answer = site.page.evaluate(script, None, SECOND, 0).await.unwrap();
        assert_eq!((answer.text.as_str(), answer.threw), (text, false));
    }
    let e = site.page.evaluate("  ", None, SECOND, 0).await.unwrap_err();
    assert_eq!(e.kind, Kind::Argument);
}

#[tokio::test]
async fn a_script_is_read_as_it_was_meant() {
    let site = scripts(|script| match script {
        "({a: 1}\n)" => number(1),
        "({ let a = 1; a }\n)" => syntax("Unexpected identifier 'a'"),
        "{ let a = 1; a }" => number(2),
        "return 3" => syntax("Illegal return statement"),
        "(async () => {return 3\n})()" => number(3),
        other => panic!("{other}"),
    })
    .await;
    for (script, value) in [
        ("{a: 1}", "1"),
        ("{ let a = 1; a }", "2"),
        ("return 3", "3"),
    ] {
        let answer = site.page.evaluate(script, None, SECOND, 0).await.unwrap();
        assert_eq!(answer.text, value, "{script}");
    }
    let site = scripts(|_| syntax("Unexpected token ')'")).await;
    let answer = site
        .page
        .evaluate("let a = 1\nfoo(a))\na", None, SECOND, 0)
        .await
        .unwrap();
    assert!(answer.threw);
    assert_eq!(
        answer.text,
        "threw: SyntaxError: Unexpected token ')' (line 2: foo(a)))"
    );
}

#[test]
fn a_text_is_cut_into_parts_by_characters() {
    assert_eq!(part("äöü", 1, 1).unwrap(), ("ö".into(), Some(2)));
    assert_eq!(part("äöü", 1, 2).unwrap(), ("öü".into(), None));
    assert_eq!(part("äöü", 3, 0).unwrap(), (String::new(), None));
}

#[tokio::test]
async fn a_throw_names_the_line_and_no_stack() {
    let site = scripts(|_| {
        json!({"result": {}, "exceptionDetails": {"text": "Uncaught", "lineNumber": 9, "scriptId": "1", "exception":
            {"type": "object", "subtype": "error", "className": "TypeError", "description":
            "TypeError: a is null\n    at Shop.load (https://u:pw@shop.example/app.js:12:5)\n    at <anonymous>:2:3\n    at x (https://shop.example/b.js:1:1)"}}})
        .into()
    })
    .await;
    let answer = site
        .page
        .evaluate("const s = new Shop()\ns.load(null)", None, SECOND, 0)
        .await
        .unwrap();
    assert!(answer.threw);
    assert_eq!(
        answer.text,
        "threw: TypeError: a is null (in load, https://shop.example/app.js:12, called from line 2: s.load(null))"
    );
}

#[tokio::test]
async fn what_chrome_says_of_a_script_it_did_not_run_stays_out() {
    let site = scripts(|_| Reply::Error("Uncaught hunter2")).await;
    let e = site.page.evaluate("1", None, SECOND, 0).await.unwrap_err();
    assert!(!e.text.contains("hunter2"), "{e}");
    let site = scripts(|_| Reply::Error("Inspected target navigated or closed")).await;
    let e = site.page.evaluate("1", None, SECOND, 0).await.unwrap_err();
    assert!(
        e.kind == Kind::Script && e.text.contains("another document"),
        "{e}"
    );
}

#[tokio::test]
async fn a_script_that_does_not_end_is_given_up_and_a_busy_page_is_freed() {
    let short = Duration::from_millis(50);
    // The page answers everything else: a promise that never settles.
    let site = scripts(|script| match script {
        "1" => number(1),
        _ => Reply::Nothing,
    })
    .await;
    let e = site
        .page
        .evaluate("wait", None, short, 0)
        .await
        .unwrap_err();
    assert!(
        e.kind == Kind::TimedOut && e.text.contains("has not settled"),
        "{e}"
    );
    assert!(site.fake.calls_of("Runtime.terminateExecution").is_empty());
    assert!(site.page.evaluated(0, 0).is_err());

    let site = scripts(|_| Reply::Nothing).await;
    let e = site
        .page
        .evaluate("loop", None, short, 0)
        .await
        .unwrap_err();
    assert!(
        e.kind == Kind::TimedOut && e.text.contains("was stopped"),
        "{e}"
    );
    assert_eq!(site.fake.calls_of("Runtime.terminateExecution").len(), 1);

    // Chrome's own stop, told late: the page is not busy any more by then.
    let site = scripts(|script| match script {
        "1" => number(1),
        _ => {
            std::thread::sleep(Duration::from_millis(500));
            Reply::Error("Internal error")
        }
    })
    .await;
    let e = site
        .page
        .evaluate("loop", None, short, 0)
        .await
        .unwrap_err();
    assert!(e.text.contains("was stopped"), "{e}");
}

#[tokio::test]
async fn a_long_answer_is_read_in_parts_that_hide_what_the_whole_hides() {
    let site = scripts(|_| json!({"result": {"type": "string", "value": format!("{}Zq8Kp2Wm{}", "é".repeat(3996), "b".repeat(5000))}}).into()).await;
    site.page.book().hold("Zq8Kp2Wm");
    let first = site.page.evaluate("big", None, SECOND, 0).await.unwrap();
    assert_eq!(first.text.chars().count(), 4000);
    assert_eq!(first.next, Some(4000));
    let mut all = first.text;
    let mut next = first.next;
    while let Some(from) = next {
        let part = site.page.evaluated(from, 3000).unwrap();
        all.push_str(&part.text);
        next = part.next;
    }
    assert!(all.contains("é••••b") && !all.contains("Zq8") && !all.contains("2Wm"));
    assert_eq!(site.fake.calls_of("Runtime.evaluate").len(), 1);
    assert!(site.page.evaluated(99_999, 0).is_err());

    // One that is typed only now is hidden in the answer from before.
    site.page.book().hold("bbbbbbb");
    assert!(
        !site
            .page
            .evaluated(4000, 0)
            .unwrap()
            .text
            .contains("bbbbbbb")
    );
}

#[tokio::test]
async fn a_function_gets_its_element_in_the_elements_own_world() {
    let site = site().await;
    site.fake.on(
        "DOM.resolveNode",
        |_| json!({"object": {"type": "object", "objectId": "NODE"}}),
    );
    site.fake.on(
        "Runtime.callFunctionOn",
        |call| match call.params["functionDeclaration"].as_str().unwrap() {
            "el => el.value" => Reply::from(json!({"result": {"type": "string", "value": "x"}})),
            _ => Reply::Error("Given expression does not evaluate to a function"),
        },
    );
    let root = site.page.root();
    site.page.number(&root, 11, "button \"Go\"");
    let run = |script: &'static str, r: &'static str| {
        let page = site.page.clone();
        async move { page.evaluate(script, Some(r), SECOND, 0).await }
    };
    assert_eq!(run("el => el.value;", "e1").await.unwrap().text, "\"x\"");
    let call = &site.fake.calls_of("Runtime.callFunctionOn")[0];
    assert_eq!(call["arguments"], json!([{"objectId": "NODE"}]));
    assert_eq!(
        site.fake.calls_of("DOM.resolveNode")[0]["executionContextId"],
        Value::Null
    );
    let answer = run("1", "e1").await.unwrap();
    assert!(answer.threw && answer.text.contains("give a function"));
    assert_eq!(run("el => 1", "e9").await.unwrap_err().kind, Kind::StaleRef);
}
