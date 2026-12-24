use serde_json::{Value, json};

use super::*;
use crate::testing::{Site, site};

impl Site {
    fn logs(&self, kind: &str, args: Value) {
        self.emit(
            "Runtime.consoleAPICalled",
            json!({"type": kind, "args": args, "stackTrace": {"callFrames":
                [{"url": "https://ada:pw@shop.example/app.js", "lineNumber": 6}]}}),
        );
    }

    fn says(&self, kind: &str, text: &str) {
        self.logs(kind, json!([{"type": "string", "value": text}]));
    }

    /// The lines without number and time.
    async fn lines(&self, look: ConsoleLook) -> Vec<String> {
        self.settled().await;
        let logged = self.page.console(&look);
        let short = |l: &String| {
            let (front, text) = l.split_once(" · ").unwrap();
            let level = front.split(' ').nth(1).unwrap();
            let count = front.split_once('×').map_or("", |(_, n)| n);
            format!("{level}{count} {text}")
        };
        logged.lines.iter().map(short).collect()
    }
}

fn all() -> ConsoleLook {
    ConsoleLook {
        since: Some(0),
        ..ConsoleLook::default()
    }
}

const AT: &str = " · https://shop.example/app.js:7";

#[tokio::test]
async fn lines_have_level_place_and_readable_values() {
    let site = site().await;
    assert_eq!(site.fake.calls_of("Runtime.enable").len(), 1);
    site.logs(
        "log",
        json!([{"type": "string", "value": "hello"}, {"type": "number", "value": 3}]),
    );
    site.says("debug", "noise");
    site.says("warning", "careful");
    site.says("assert", "nope");
    site.says("clear", "");
    site.logs(
        "error",
        json!([{"type": "string", "value": "%cshop%c took %s, 100%%"}, {"type": "string", "value": "color:red"},
            {"type": "string", "value": ""}, {"type": "number", "value": 5}]),
    );
    site.emit(
        "Runtime.exceptionThrown",
        json!({"exceptionDetails": {"text": "Uncaught (in promise)", "exceptionId": 1, "lineNumber": 0, "exception":
            {"type": "object", "subtype": "error", "description": "TypeError: x is undefined\n    at load (https://shop.example/app.js:9:1)"}}}),
    );
    site.emit(
        "Log.entryAdded",
        json!({"entry": {"level": "error", "source": "network", "text": "Failed to load resource", "url": "https://shop.example/x"}}),
    );
    assert_eq!(
        site.lines(ConsoleLook::default()).await,
        [
            format!("log hello 3{AT}"),
            format!("debug noise{AT}"),
            format!("warn careful{AT}"),
            format!("error Assertion failed: nope{AT}"),
            format!("error shop took 5, 100%{AT}"),
            "error Uncaught (in promise) TypeError: x is undefined · https://shop.example/app.js:9"
                .into(),
            "error Failed to load resource · https://shop.example/x".into(),
        ]
    );
    assert!(site.lines(ConsoleLook::default()).await.is_empty());

    let warn = ConsoleLook {
        level: Some("warning".parse().unwrap()),
        ..all()
    };
    assert_eq!(site.lines(warn).await.len(), 5);
    let text = ConsoleLook {
        text: Some("HELLO".into()),
        ..all()
    };
    assert_eq!(site.lines(text).await.len(), 1);
    assert!("loud".parse::<Level>().is_err());
    let few = site.page.console(&ConsoleLook { limit: 2, ..all() });
    assert_eq!((few.lines.len(), few.more, few.next), (2, 5, 2));
}

#[tokio::test]
async fn chromes_advice_is_told_only_when_asked_for() {
    let site = site().await;
    site.emit(
        "Log.entryAdded",
        json!({"entry": {"level": "verbose", "source": "recommendation", "text": "[DOM] Input elements should have autocomplete attributes"}}),
    );
    site.says("debug", "from the page");
    assert_eq!(
        site.lines(all()).await,
        [format!("debug from the page{AT}")]
    );
    let debug = ConsoleLook {
        level: Some(Level::Debug),
        ..all()
    };
    assert_eq!(site.lines(debug).await.len(), 2);
}

#[tokio::test]
async fn repeated_lines_are_counted_until_they_are_read() {
    let site = site().await;
    for _ in 0..3 {
        site.says("log", "tick");
        site.says("log", "tock");
    }
    let lines = site.lines(ConsoleLook::default()).await;
    assert_eq!(lines, [format!("log3 tick{AT}"), format!("log3 tock{AT}")]);
    site.says("log", "tick");
    let lines = site.lines(ConsoleLook::default()).await;
    assert_eq!(lines, [format!("log tick{AT}")]);
}

#[tokio::test]
async fn an_object_is_told_in_full_and_changes_nothing() {
    let site = site().await;
    site.fake.on(
        "Runtime.callFunctionOn",
        |_| json!({"result": {"value": {"text": "{a: {b: 1}}", "length": 11}}}),
    );
    let object = json!([{"type": "string", "value": "got"}, {"type": "object", "className": "Object", "description": "Object",
        "objectId": "7", "preview": {"overflow": false, "properties": [{"name": "a", "type": "object", "value": "Object"}]}}]);
    site.logs("log", object.clone());
    while site.lines(all()).await != [format!("log got {{a: {{b: 1}}}}{AT}")] {
        tokio::task::yield_now().await;
    }
    let call = &site.fake.calls_of("Runtime.callFunctionOn")[0];
    assert!(call["throwOnSideEffect"] == true && call["objectId"] == "7");

    // A page that logs in a loop is not asked for each.
    for _ in 0..3 * OBJECTS {
        site.logs("log", object.clone());
    }
    site.settled().await;
    site.conn.browser().tell("Fence", ()).await.unwrap();
    tokio::time::sleep(Duration::from_millis(50)).await;
    assert!(site.fake.calls_of("Runtime.callFunctionOn").len() <= OBJECTS + 1);
}

#[tokio::test]
async fn an_error_that_is_caught_later_is_none() {
    let site = site().await;
    let threw = |id: i64| {
        json!({"exceptionDetails": {"text": "Uncaught (in promise)", "exceptionId": id, "lineNumber": 0,
            "exception": {"type": "string", "value": format!("e{id}")}}})
    };
    site.emit("Runtime.exceptionThrown", threw(1));
    site.emit("Runtime.exceptionThrown", threw(2));
    site.emit(
        "Runtime.exceptionRevoked",
        json!({"reason": "", "exceptionId": 1}),
    );
    assert_eq!(site.lines(all()).await, ["error Uncaught (in promise) e2"]);
}

#[tokio::test]
async fn the_console_is_bounded_and_says_what_it_lost() {
    let site = site().await;
    for n in 0..ENTRIES + 50 {
        site.says("log", &format!("m{n}"));
    }
    site.settled().await;
    let look = ConsoleLook {
        limit: 200,
        ..ConsoleLook::default()
    };
    let logged = site.page.console(&look);
    assert_eq!((logged.lines.len(), logged.missed), (ENTRIES, 50));
    assert!(logged.lines[0].contains("· m50 ·"));
    for n in 0..100 {
        site.says("log", &format!("{n}{}", "é".repeat(5000)));
    }
    let lines = site.lines(look).await;
    assert!(lines.len() < 100 && lines.iter().all(|l| l.chars().count() < TEXT + 100));
    let (_, bytes) = site.page.parts().console.lock().feed.size();
    assert!(bytes <= BYTES);
}

#[tokio::test]
async fn a_password_is_in_no_line_also_where_chrome_cut_it() {
    let site = site().await;
    site.says("log", "before Zq8Kp2Wm7Xr4");
    site.page.book().hold("Zq8Kp2Wm7Xr4");
    site.logs(
        "log",
        json!([{"type": "object", "className": "Object", "description": "Object", "preview": {"overflow": false,
            "properties": [{"name": "body", "type": "string", "value": "{\"p\":\"Zq8Kp2…rest"}]}}]),
    );
    let lines = site.lines(all()).await.join("\n");
    assert!(
        !lines.contains("Zq8") && lines.contains("before ••••"),
        "{lines}"
    );
}
