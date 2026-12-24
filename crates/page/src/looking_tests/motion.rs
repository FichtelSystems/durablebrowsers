//! Motion and animations.

use std::sync::Arc;
use std::time::Duration;

use parking_lot::Mutex;
use serde_json::{Value, json};

use super::{eventually, page_of};
use crate::testing::{Site, TAB};
use crate::{Animate, Animated, How, Kind, picture};

#[tokio::test]
async fn motion_is_given_to_the_shown_document_and_those_to_come() {
    let site = page_of(1425.0, 900.0, 0.0).await;
    site.fake.on(
        "Page.addScriptToEvaluateOnNewDocument",
        |_| json!({"identifier": "7"}),
    );
    let reduced = |site: &Site| {
        let calls = site.fake.calls_of("Emulation.setEmulatedMedia");
        calls.last().unwrap()["features"][0]["value"].clone()
    };
    let page = &site.page;
    assert_eq!(page.motion(), "page");
    page.set_motion("reduced").await.unwrap();
    assert_eq!(reduced(&site), "reduce");
    assert!(
        site.fake
            .calls_of("Page.addScriptToEvaluateOnNewDocument")
            .is_empty()
    );
    page.set_motion("off").await.unwrap();
    let stilled = site.fake.calls_of("Runtime.evaluate");
    let last = |calls: &[Value]| calls.last().unwrap()["expression"].to_string();
    assert!(last(&stilled).contains("adoptedStyleSheets = [...document"));
    page.set_motion("page").await.unwrap();
    assert_eq!(reduced(&site), "");
    assert_eq!(
        site.fake
            .calls_of("Page.removeScriptToEvaluateOnNewDocument"),
        [json!({"identifier": "7"})]
    );
    assert!(last(&site.fake.calls_of("Runtime.evaluate")).contains("filter"));
    let e = page.set_motion("fast").await.unwrap_err();
    assert_eq!(e.kind, Kind::Argument);
    assert_eq!(page.motion(), "page");

    // A frame of another process gets it when it is attached.
    page.set_motion("off").await.unwrap();
    site.emit(
        "Target.attachedToTarget",
        json!({"sessionId": "S1", "targetInfo": {"targetId": "F1", "type": "iframe"}}),
    );
    eventually(|| {
        let calls = site.fake.calls();
        calls
            .iter()
            .any(|c| c.session == "S1" && c.method == "Page.addScriptToEvaluateOnNewDocument")
    })
    .await;
}

/// A page where a click starts two animations, and what is done to its clock.
async fn animated(starts: bool) -> (Site, String, Arc<Mutex<Vec<String>>>) {
    let site = page_of(1425.0, 900.0, 0.0).await;
    let clock: Arc<Mutex<Vec<String>>> = Arc::default();
    let marks = clock.clone();
    site.fake.on("Runtime.evaluate", move |call| {
        let script = call.params["expression"].as_str().unwrap_or_default();
        if script.contains("durablebrowsers clock") {
            marks.lock().push("start".into());
            return json!({"result": {"objectId": "CLOCK"}});
        }
        json!({"result": {"value": null}})
    });
    let marks = clock.clone();
    site.fake.on("Runtime.callFunctionOn", move |call| {
        let function = call.params["functionDeclaration"].as_str().unwrap();
        if function.contains("durablebrowsers keyframes") {
            return json!({"result": {"value": ["opacity", "backgroundColor", "bad prop;"]}});
        }
        if function.contains("async function (need, at, many)") {
            let ready = json!({"state": "ok", "points": [[20, 30]], "box": [10, 20, 20, 20]});
            return json!({"result": {"value": ready}});
        }
        marks.lock().push(if function.contains("advance") {
            format!("step {}", call.params["arguments"][0]["value"])
        } else {
            "stop".into()
        });
        json!({"result": {}})
    });
    site.fake
        .on("DOM.resolveNode", |_| json!({"object": {"objectId": "O"}}));
    site.fake.on(
        "Animation.resolveAnimation",
        |_| json!({"remoteObject": {"objectId": "A"}}),
    );
    site.fake.on(
        "Accessibility.getPartialAXTree",
        |_| json!({"nodes": [{"backendDOMNodeId": 5, "role": {"value": "dialog"}, "name": {"value": "Cookies"}}]}),
    );
    site.fake.on(
        "DOM.getContentQuads",
        |_| json!({"quads": [[0, 0, 100, 0, 100, 20, 0, 20]]}),
    );
    let fake = site.fake.clone();
    site.fake.on("Input.dispatchMouseEvent", move |call| {
        if starts && call.params["type"] == "mouseReleased" {
            for animation in [
                json!({
                    "id": "a1", "name": "opacity", "type": "CSSTransition",
                    "source": {"duration": 300, "iterations": 1, "easing": "ease-out", "backendNodeId": 5},
                }),
                json!({
                    "id": "a2", "name": "grow", "type": "CSSAnimation",
                    "source": {"duration": 200, "delay": 100, "iterations": 1, "easing": "linear"},
                }),
            ] {
                fake.emit(TAB, "Animation.animationStarted", json!({"animation": animation}));
            }
        }
        json!({})
    });
    let root = site.page.root();
    let r = site
        .page
        .spell(site.page.number(&root, 11, "button \"Go\""));
    (site, r, clock)
}

async fn animate(site: &Site, r: &str, how: How, separate: bool) -> crate::Result<Animated> {
    let options = Animate {
        r: Some(r),
        act: "",
        how,
        separate,
    };
    site.page.animate(&options).await
}

fn seeks(site: &Site) -> Vec<String> {
    let seeks = site.fake.calls_of("Animation.seekAnimations");
    let said = |s: &Value| {
        format!(
            "{}@{}",
            s["animations"][0].as_str().unwrap(),
            s["currentTime"]
        )
    };
    seeks.iter().map(said).collect()
}

fn is_back(site: &Site) -> bool {
    let rates = site.fake.calls_of("Animation.setPlaybackRate");
    rates.last().unwrap()["playbackRate"] == 1
        && site.fake.calls_of("Animation.disable").len()
            == site.fake.calls_of("Animation.enable").len()
}

#[tokio::test]
async fn every_animation_is_moved_to_every_position() {
    let (site, r, clock) = animated(true).await;
    let seen = animate(&site, &r, How::Positions(vec![]), false)
        .await
        .unwrap();
    let said: Vec<String> = seen.animations.iter().map(ToString::to_string).collect();
    assert_eq!(
        said,
        [
            "transition opacity 300 ms ease-out on dialog \"Cookies\" [ref=e2]",
            "animation grow (opacity, background-color) 200 ms after 100 ms linear",
        ]
    );
    assert_eq!(seen.acted.as_deref(), Some("button \"Go\""));
    assert_eq!(
        seen.labels,
        [
            "0% 0 ms",
            "25% 75 ms",
            "50% 150 ms",
            "75% 225 ms",
            "100% 300 ms"
        ]
    );
    // At their end first, where they are named.
    let wanted: Vec<String> = [300, 0, 75, 150, 225, 300]
        .iter()
        .flat_map(|t| [format!("a1@{t}.0"), format!("a2@{t}.0")])
        .collect();
    assert_eq!(seeks(&site), wanted);
    assert!(is_back(&site) && clock.lock().is_empty());
    assert_eq!(seen.pictures.len(), 1);
    let (w, h) = picture::size(&seen.pictures[0]).unwrap();
    assert!(w <= 1500 && h <= 1500, "{w}x{h}");

    let some = animate(&site, &r, How::Positions(vec![0.5, 1.0]), true)
        .await
        .unwrap();
    assert_eq!(some.labels, ["50% 150 ms", "100% 300 ms"]);
    assert_eq!(some.pictures.len(), 2);
}

#[tokio::test]
async fn steps_let_so_much_of_the_pages_time_pass() {
    let (site, r, clock) = animated(true).await;
    let steps = |every, frames| How::Steps {
        every: Duration::from_millis(every),
        frames,
    };
    let seen = animate(&site, &r, steps(150, 3), false).await.unwrap();
    assert_eq!(seen.labels, ["0 ms", "150 ms", "300 ms"]);
    assert_eq!(*clock.lock(), ["start", "step 150", "step 150", "stop"]);
    assert_eq!(seeks(&site)[6..], ["a1@300.0", "a2@300.0"]);

    // What the timeline does not know is looked at all the same.
    let (site, r, clock) = animated(false).await;
    let seen = animate(&site, &r, steps(0, 2), false).await.unwrap();
    assert_eq!((seen.labels.len(), seen.pictures.len()), (2, 1));
    assert_eq!(*clock.lock(), ["start", "step 50", "stop"]);
    let seen = animate(&site, &r, How::Positions(vec![]), false)
        .await
        .unwrap();
    assert!(seen.animations.is_empty() && seen.pictures.is_empty());
    assert!(is_back(&site));
}

#[tokio::test]
async fn a_call_that_fails_gives_the_page_its_time_back() {
    let (site, r, clock) = animated(true).await;
    site.fake.on("Animation.seekAnimations", |_| {
        cdp::fake::Reply::Error("no")
    });
    let steps = How::Steps {
        every: Duration::ZERO,
        frames: 2,
    };
    assert!(animate(&site, &r, steps.clone(), false).await.is_err());
    assert_eq!(*clock.lock(), ["start", "stop"]);
    assert!(is_back(&site));

    // Or that is given up by its caller.
    site.fake
        .on("Animation.seekAnimations", |_| cdp::fake::Reply::Nothing);
    let given_up = animate(&site, &r, steps, false);
    let given_up = tokio::time::timeout(Duration::from_millis(1000), given_up);
    assert!(given_up.await.is_err());
    eventually(|| clock.lock().last().unwrap() == "stop" && is_back(&site)).await;
}

#[tokio::test]
async fn motion_that_is_off_is_let_for_the_call() {
    let (site, r, _) = animated(true).await;
    site.fake.on(
        "Page.addScriptToEvaluateOnNewDocument",
        |_| json!({"identifier": "7"}),
    );
    site.page.set_motion("off").await.unwrap();
    let seen = animate(&site, &r, How::Positions(vec![1.0]), false)
        .await
        .unwrap();
    assert!(seen.lifted && seen.animations.len() == 2);
    assert_eq!(site.page.motion(), "off");
    let count = |method: &str| site.fake.calls_of(method).len();
    assert_eq!(count("Page.addScriptToEvaluateOnNewDocument"), 2);
    assert_eq!(count("Page.removeScriptToEvaluateOnNewDocument"), 1);
}

#[tokio::test]
async fn what_an_animation_cannot_be_asked_is_refused() {
    let (site, r, _) = animated(true).await;
    let steps = |every, frames| How::Steps {
        every: Duration::from_millis(every),
        frames,
    };
    for wrong in [
        How::Positions(vec![0.0; 9]),
        How::Positions(vec![1.5]),
        How::Positions(vec![f64::NAN]),
        steps(50, 9),
        steps(3_600_000, 2),
    ] {
        let e = animate(&site, &r, wrong, false).await.unwrap_err();
        assert_eq!(e.kind, Kind::Argument);
    }
    for (r, act) in [(None, "click"), (Some(r.as_str()), "poke")] {
        let options = Animate {
            r,
            act,
            how: How::Positions(vec![]),
            separate: false,
        };
        let e = site.page.animate(&options).await.unwrap_err();
        assert_eq!(e.kind, Kind::Argument);
    }
    assert!(site.fake.calls_of("Animation.enable").is_empty());
}
