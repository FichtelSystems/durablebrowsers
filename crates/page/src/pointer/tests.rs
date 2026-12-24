use std::time::Duration;

use cdp::fake::Reply;
use serde_json::json;

use crate::act::tests::{button, mouse, state, until};
use crate::testing::TAB;
use crate::{Direction, Drag, Kind, Modifier, Point, Scroll, Wheel};

#[tokio::test]
async fn a_scroll_says_where_the_box_is() {
    let (site, script) = button(&[state("ok")]).await;
    let place = |at: i64| json!({"value": {"at": at, "max": 1100, "page": true}});
    script.says("function (dir, first, by)", place(720));
    let o = Scroll {
        direction: Some(Direction::Down),
        ..Scroll::default()
    };
    let done = site.page.scroll(&o).await.unwrap();
    assert_eq!(done.how, "the page is at 720 of 1100 px");
    let wheel = &site.fake.calls_of("Input.dispatchMouseEvent")[0];
    assert_eq!(
        (&wheel["deltaY"], &wheel["x"]),
        (&json!(720.0), &json!(720.0))
    );
    script.says("function (dir, first, by)", place(1100));
    let done = site.page.scroll(&o).await.unwrap();
    assert!(done.how.ends_with("(the end)"), "{}", done.how);

    let turn = |r: Option<&str>, at, dy| Scroll {
        r: r.map(str::to_string),
        wheel: Some(Wheel {
            at,
            dy,
            modifiers: vec![Modifier::Control],
            ..Wheel::default()
        }),
        ..Scroll::default()
    };
    script.says(
        "globalThis.wheel ||",
        json!({"value": {"seen": true, "taken": true}}),
    );
    let done = site
        .page
        .scroll(&turn(Some("e1"), None, -120.0))
        .await
        .unwrap();
    assert_eq!(done.how, "the page took it");
    for wrong in [
        Scroll::default(),
        turn(Some("e1"), None, 0.0),
        turn(None, Some(Point { x: 1.0, y: 1.0 }), 5.0),
        Scroll {
            direction: Some(Direction::Up),
            ..turn(None, None, 5.0)
        },
    ] {
        let e = site.page.scroll(&wrong).await.unwrap_err();
        assert_eq!(e.kind, Kind::Argument, "{wrong:?}");
    }
    assert!("sideways".parse::<Direction>().is_err());
}

#[tokio::test]
async fn a_drag_is_told_by_what_became_of_its_elements() {
    let (site, script) = button(&[state("ok")]).await;
    let o = Drag {
        from: "e1".into(),
        to: Some("e1".into()),
        steps: Some(1),
        ..Drag::default()
    };
    for (effect, took, says) in [
        (
            json!({"sorted": true, "changed": true}),
            Some(true),
            "among its elements",
        ),
        (json!({"filled": true}), Some(true), "what the target holds"),
        (
            json!({"changed": true}),
            None,
            "something else on the page changed",
        ),
        (
            json!({"gone": true, "changed": true}),
            None,
            "drew the element anew",
        ),
        (json!({}), Some(false), "nothing changed"),
    ] {
        script.says("const slider =", json!({"value": effect}));
        let done = site.page.drag(&o).await.unwrap();
        assert_eq!(done.took, took, "{done:?}");
        assert!(done.how.contains(says), "{done:?}");
    }
}

#[tokio::test]
async fn a_drag_of_the_page_is_carried_and_dropped() {
    let (site, script) = button(&[json!({
        "state": "ok", "points": [[20.0, 30.0]], "box": [10.0, 20.0, 20.0, 20.0], "draggable": true,
    })])
    .await;
    script.says("const slider =", json!({"value": {
        "dropped": true, "changed": false, "valued": false, "value": "", "place": [], "moved": false,
    }}));
    let fake = site.fake.clone();
    site.fake.on("Input.dispatchMouseEvent", move |call| {
        if call.params["x"] == 26.0 {
            let data =
                json!({"data": {"items": [], "dragOperationsMask": 1, "files": ["C:/secret"]}});
            fake.emit(TAB, "Input.dragIntercepted", data);
        }
        json!({})
    });
    let o = Drag {
        from: "e1".into(),
        by: Some(Point { x: 100.0, y: 0.0 }),
        steps: Some(2),
        ..Drag::default()
    };
    let done = site.page.drag(&o).await.unwrap();
    assert_eq!(
        (done.took, done.how.as_str()),
        (Some(true), "the page took the drop")
    );
    let events = site.fake.calls_of("Input.dispatchDragEvent");
    let kinds: Vec<&str> = events.iter().filter_map(|e| e["type"].as_str()).collect();
    assert_eq!((kinds[0], *kinds.last().unwrap()), ("dragEnter", "drop"));
    assert!(events.iter().all(|e| e["data"].get("files").is_none()));
    assert_eq!(
        mouse(&site).last().unwrap(),
        "mouseReleased 120.0,30.0 left 0"
    );
    let intercepts = site.fake.calls_of("Input.setInterceptDrags");
    assert_eq!(
        intercepts,
        [json!({"enabled": true}), json!({"enabled": false})]
    );
}

#[tokio::test]
async fn a_drag_that_fails_leaves_no_button_down() {
    let (site, _) = button(&[state("ok")]).await;
    site.fake.on("Input.dispatchMouseEvent", |call| {
        if call.params["x"] == 24.0 {
            return Reply::Error("Internal error");
        }
        json!({}).into()
    });
    let mut o = Drag {
        from: "e1".into(),
        by: Some(Point { x: 100.0, y: 0.0 }),
        ..Drag::default()
    };
    site.page.drag(&o).await.unwrap_err();
    until(|| mouse(&site).last().unwrap().starts_with("mouseReleased")).await;
    until(|| site.fake.calls_of("Input.setInterceptDrags").len() == 2).await;

    o.by = Some(Point { x: -500.0, y: 0.0 });
    let e = site.page.drag(&o).await.unwrap_err();
    assert!(e.text.contains("ends outside the view"), "{e}");
    for wrong in [
        Drag {
            by: None,
            ..o.clone()
        },
        Drag {
            to: Some("e1".into()),
            ..o.clone()
        },
        Drag {
            at: Some(Point { x: 0.0, y: 0.0 }),
            ..o.clone()
        },
        Drag {
            steps: Some(51),
            ..o.clone()
        },
        Drag {
            pause: Duration::from_secs(3),
            ..o.clone()
        },
    ] {
        let e = site.page.drag(&wrong).await.unwrap_err();
        assert_eq!(e.kind, Kind::Argument, "{wrong:?}");
    }
}
