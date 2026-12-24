//! Looking at a page, on the fake browser.

use std::collections::BTreeMap;
use std::sync::Arc;
use std::sync::atomic::{AtomicU64, Ordering};
use std::time::Duration;

use base64::Engine;
use base64::prelude::BASE64_STANDARD;
use image::{Rgb, RgbImage};
use parking_lot::Mutex;
use serde_json::{Value, json};

use crate::testing::{Site, site};
use crate::{Kind, Light, Look, Rect, ShotOptions, picture};

mod cast;
mod motion;
mod time;

/// A JPEG of one grey, as Chrome sends it.
pub(crate) fn grey(width: u32, height: u32, level: u8) -> String {
    static MADE: Mutex<BTreeMap<(u32, u32, u8), String>> = Mutex::new(BTreeMap::new());
    // Pictures take long to make in a build that is not optimized, so each is made once.
    let mut made = MADE.lock();
    made.entry((width, height, level))
        .or_insert_with(|| {
            // Of a whole page only the size is looked at, which its head says.
            let drawn = if height > 3000 { 16 } else { height };
            let picture = RgbImage::from_pixel(width, drawn, Rgb([level; 3]));
            let mut jpeg = picture::encode(&picture, 80).unwrap();
            let head = jpeg.windows(2).position(|w| w == [0xff, 0xc0]).unwrap();
            jpeg[head + 5..head + 7].copy_from_slice(&(height as u16).to_be_bytes());
            BASE64_STANDARD.encode(jpeg)
        })
        .clone()
}

/// A page of a size, scrolled by `y`, that is pictured as Chrome would.
pub(crate) async fn page_of(width: f64, height: f64, y: f64) -> Site {
    let site = site().await;
    draws(&site, width, height, y);
    site
}

pub(crate) fn draws(site: &Site, width: f64, height: f64, y: f64) {
    let scrolled = Arc::new(AtomicU64::new(y as u64));
    let at = scrolled.clone();
    site.fake.on("Page.getLayoutMetrics", move |_| {
        json!({
            "cssVisualViewport": {
                "pageX": 0, "pageY": at.load(Ordering::SeqCst), "clientWidth": 1425, "clientHeight": 900,
            },
            "cssContentSize": {"width": width, "height": height},
        })
    });
    site.fake.on("Runtime.evaluate", move |call| {
        let script = call.params["expression"].as_str().unwrap_or_default();
        if let Some(top) = script
            .split("top: ")
            .nth(1)
            .filter(|_| script.starts_with("scrollTo"))
        {
            let top = top.split(',').next().unwrap().parse().unwrap();
            scrolled.store(top, Ordering::SeqCst);
        }
        json!({"result": {"value": null}})
    });
    let page = site.page.clone();
    site.fake.on("Page.captureScreenshot", move |call| {
        let view = page.viewport();
        let clip = &call.params["clip"];
        let side = |name: &str, own: u32| {
            let scale = clip["scale"].as_f64().unwrap_or(1.0) * view.scale;
            (clip[name].as_f64().unwrap_or(f64::from(own)) * scale).round() as u32
        };
        // As tall as it was asked for, but not a picture that takes seconds to make.
        json!({"data": grey(side("width", view.width), side("height", view.height), 200)})
    });
}

fn last_shot(site: &Site) -> Value {
    site.fake
        .calls_of("Page.captureScreenshot")
        .pop()
        .expect("a picture")
}

#[tokio::test]
async fn a_picture_is_at_most_1280_wide_and_says_how_it_is_scaled() {
    let site = page_of(1425.0, 3000.0, 700.0).await;
    let shot = site.page.screenshot(&ShotOptions::default()).await.unwrap();
    assert_eq!((shot.width, shot.height), (1280, 800));
    assert_eq!(shot.what, "view");
    assert_eq!(
        shot.notes,
        ["the picture is 1280x800 of 1440x900 CSS pixels: 1 of its pixels is 1.125"]
    );
    // A clip is counted from the top of the page.
    assert_eq!(last_shot(&site)["clip"]["y"], 700.0);
    assert!(last_shot(&site)["captureBeyondViewport"].is_null());

    let options = ShotOptions {
        max_width: 4000,
        ..ShotOptions::default()
    };
    let shot = site.page.screenshot(&options).await.unwrap();
    assert_eq!((shot.width, shot.notes.len()), (1440, 0));
    assert!(last_shot(&site)["clip"].is_null());
}

#[tokio::test]
async fn a_part_of_the_page_is_pictured() {
    let site = page_of(1425.0, 3000.0, 700.0).await;
    let clip = |x: f64, y: f64, width: f64, height: f64, full_page: bool| ShotOptions {
        clip: Some(Rect {
            x,
            y,
            width,
            height,
        }),
        full_page,
        ..ShotOptions::default()
    };
    let shot = site
        .page
        .screenshot(&clip(10.0, 20.0, 300.0, 200.0, false))
        .await
        .unwrap();
    assert_eq!((shot.width, shot.height, shot.scale), (300, 200, 1.0));
    assert!(shot.notes.is_empty());
    assert_eq!(last_shot(&site)["clip"]["y"], 720.0);
    // Of the page: from its top, and beyond the view.
    let full = clip(0.0, 2000.0, 300.0, 5000.0, true);
    let shot = site.page.screenshot(&full).await.unwrap();
    assert_eq!(shot.height, 1000);
    let sent = last_shot(&site);
    assert_eq!(
        (&sent["clip"]["y"], &sent["captureBeyondViewport"]),
        (&json!(2000.0), &json!(true))
    );
    for (wrong, kind) in [
        (clip(-1.0, 0.0, 10.0, 10.0, false), Kind::Argument),
        (clip(0.0, 0.0, 0.0, 10.0, false), Kind::Argument),
        (clip(5000.0, 0.0, 10.0, 10.0, false), Kind::Argument),
    ] {
        assert_eq!(site.page.screenshot(&wrong).await.unwrap_err().kind, kind);
    }
    let both = ShotOptions {
        r: Some("e1"),
        ..full
    };
    assert_eq!(
        site.page.screenshot(&both).await.unwrap_err().kind,
        Kind::Argument
    );
}

#[tokio::test]
async fn a_page_taller_than_a_picture_says_what_is_missing() {
    let site = page_of(1280.0, 40_000.0, 500.0).await;
    let whole = ShotOptions {
        full_page: true,
        ..ShotOptions::default()
    };
    let shot = site.page.screenshot(&whole).await.unwrap();
    assert_eq!((shot.height, shot.what.as_str()), (16384, "page"));
    let note = &shot.notes[0];
    assert!(note.contains("this one 0 to 16384 of 40000"), "{note}");
    // The call that is named shows the rest.
    let args = note.split("browser_screenshot ").nth(1).unwrap();
    let args: Value = serde_json::from_str(args).unwrap();
    assert_eq!(args["fullPage"], true);
    let next = ShotOptions {
        full_page: true,
        clip: Some(serde_json::from_value(args["clip"].clone()).unwrap()),
        ..ShotOptions::default()
    };
    let shot = site.page.screenshot(&next).await.unwrap();
    assert_eq!(last_shot(&site)["clip"]["y"], 16384.0);
    assert_eq!((shot.height, shot.notes.len()), (16384, 0));
    // It was scrolled to the top for each and is back where it was.
    let at = site.page.in_view().await.unwrap();
    assert_eq!(at.y, 500.0);
}

#[tokio::test]
async fn an_element_is_pictured_where_it_is() {
    let site = page_of(1425.0, 3000.0, 700.0).await;
    // One that wraps has a box a line.
    site.fake.on("DOM.getContentQuads", |_| {
        json!({"quads": [
            [100, 50, 200, 50, 200, 70, 100, 70],
            [10, 70, 60, 70, 60, 90, 10, 90],
        ]})
    });
    let root = site.page.root();
    let r = site
        .page
        .spell(site.page.number(&root, 11, "link \"More\""));
    let one = ShotOptions {
        r: Some(&r),
        ..ShotOptions::default()
    };
    let shot = site.page.screenshot(&one).await.unwrap();
    assert_eq!(shot.what, "link \"More\"");
    let clip = &last_shot(&site)["clip"];
    assert_eq!(
        (&clip["x"], &clip["y"], &clip["width"], &clip["height"]),
        (&json!(10.0), &json!(750.0), &json!(190.0), &json!(40.0))
    );
    site.fake
        .on("DOM.getContentQuads", |_| json!({"quads": []}));
    let e = site.page.screenshot(&one).await.unwrap_err();
    assert_eq!(e.kind, Kind::Hidden);
}

#[tokio::test]
async fn a_page_that_never_draws_ends_with_a_way_on() {
    let site = page_of(1425.0, 900.0, 0.0).await;
    site.fake
        .on("Page.captureScreenshot", |_| cdp::fake::Reply::Nothing);
    for e in [
        site.page
            .screenshot(&ShotOptions::default())
            .await
            .unwrap_err(),
        site.page.still(480).await.unwrap_err(),
    ] {
        assert_eq!(e.kind, Kind::TimedOut);
        assert!(e.text.contains("browser_wait"), "{e}");
    }
}

#[tokio::test]
async fn no_picture_shows_a_secret_or_waits_for_a_dialog() {
    let site = page_of(1425.0, 900.0, 0.0).await;
    site.page.probe_secret();
    let e = site
        .page
        .screenshot(&ShotOptions::default())
        .await
        .unwrap_err();
    assert_eq!(e.kind, Kind::Refused);
    assert_eq!(site.page.still(480).await.unwrap_err().kind, Kind::Refused);
    site.navigated("L1", "https://b.example/");
    site.emit(
        "Page.javascriptDialogOpening",
        json!({"message": "Hi", "type": "alert", "url": "", "hasBrowserHandler": false}),
    );
    site.settled().await;
    let e = site.page.still(480).await.unwrap_err();
    assert_eq!(e.kind, Kind::Dialog);
    assert!(site.fake.calls_of("Page.captureScreenshot").is_empty());
}

#[tokio::test]
async fn a_still_is_small() {
    let site = page_of(1425.0, 900.0, 0.0).await;
    let still = site.page.still(480).await.unwrap();
    assert_eq!(picture::size(&still).unwrap(), (480, 300));
}

#[tokio::test]
async fn several_devices_are_in_one_picture_and_the_page_keeps_its_size() {
    let site = page_of(1425.0, 900.0, 0.0).await;
    let own = site.page.viewport();
    let crate::Devices::One(phone, name) = crate::device("iphone 15") else {
        panic!("no phone")
    };
    let looks = [
        Look {
            label: "Desktop 1440x900".into(),
            view: own.clone(),
        },
        Look {
            label: name,
            view: phone.clone(),
        },
    ];
    let shot = site.page.looks(&looks, false).await.unwrap();
    assert!(shot.width <= 1500 && shot.what.ends_with("back at 1440x900"));
    let sizes = site.fake.calls_of("Emulation.setDeviceMetricsOverride");
    let widths: Vec<u64> = sizes.iter().map(|s| s["width"].as_u64().unwrap()).collect();
    assert_eq!(widths, [1440, 1440, 393, 1440]);
    assert_eq!(site.page.viewport(), own);
    assert!(site.page.looks(&[], false).await.is_err());

    // Also when the caller hangs up in the middle.
    site.fake
        .on("Page.captureScreenshot", |_| cdp::fake::Reply::Nothing);
    let looking = site.page.looks(&looks[1..], false);
    assert!(
        tokio::time::timeout(Duration::from_millis(100), looking)
            .await
            .is_err()
    );
    eventually(|| {
        let sizes = site.fake.calls_of("Emulation.setDeviceMetricsOverride");
        sizes.len() == 6 && sizes[5]["width"] == 1440 && site.page.viewport() == own
    })
    .await;
}

#[tokio::test]
async fn a_light_page_asks_only_about_what_it_does_without() {
    let site = site().await;
    let light = Light {
        images: true,
        block: vec!["*.ads.example".into()],
        ..Light::default()
    };
    site.page.set_light(&light).await.unwrap();
    assert_eq!(
        site.fake.calls_of("Fetch.enable")[0]["patterns"],
        json!([
            {"urlPattern": "*", "resourceType": "Image"},
            {"urlPattern": "*://*.ads.example/*"},
            {"urlPattern": "*://*.ads.example:*"},
        ])
    );
    let ask = |id: &str, url: &str, kind: &str| {
        site.emit(
            "Fetch.requestPaused",
            json!({"requestId": id, "request": {"url": url, "method": "GET"}, "resourceType": kind}),
        );
    };
    ask("1", "https://a.example/a.png", "Image");
    ask("2", "https://x.ads.example/t.js", "Script");
    ask("3", "https://x.ads.example/", "Document");
    eventually(|| {
        site.fake.calls_of("Fetch.failRequest").len() == 2
            && site.fake.calls_of("Fetch.continueRequest") == [json!({"requestId": "3"})]
    })
    .await;
    assert_eq!(site.page.light(), light);
    site.page.set_light(&Light::default()).await.unwrap();
    assert_eq!(site.fake.calls_of("Fetch.disable").len(), 1);
}

pub(crate) async fn eventually(done: impl Fn() -> bool) {
    for _ in 0..600 {
        if done() {
            return;
        }
        tokio::time::sleep(Duration::from_millis(5)).await;
    }
    panic!("it did not come to that");
}
