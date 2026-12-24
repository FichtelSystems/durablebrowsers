//! Looking at pages in a real Chrome. Does nothing without `DURABLEBROWSERS_REAL_CHROME=1`.

#[path = "looking/cast.rs"]
mod cast;
mod chrome;
#[path = "looking/site.rs"]
mod site;
#[path = "looking/time.rs"]
mod time;

use std::time::{Duration, Instant};

use page::{Devices, Files, Kind, Light, Look, Page, Rect, Render, ShotOptions, device};
use site::{Pixels, Rig, near, rig};

const RED: [u8; 3] = [255, 0, 0];
const GREEN: [u8; 3] = [0, 128, 0];
const BLUE: [u8; 3] = [0, 0, 255];
const WHITE: [u8; 3] = [255, 255, 255];

fn whole() -> ShotOptions<'static> {
    ShotOptions {
        full_page: true,
        ..ShotOptions::default()
    }
}

#[tokio::test(flavor = "multi_thread")]
async fn a_text_page_is_sharp_and_small() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    page.navigate(&format!("{url}/text")).await.unwrap();
    let began = Instant::now();
    let shot = page.screenshot(&ShotOptions::default()).await.unwrap();
    let took = began.elapsed();
    site::keep("text", &shot.jpeg);
    println!("text page: {} KB in {took:?}", shot.jpeg.len() / 1024);
    assert_eq!((shot.width, shot.height), (1280, 800));
    assert!(shot.notes.len() == 1 && shot.notes[0].contains("1.125"));
    let kb = shot.jpeg.len() / 1024;
    assert!((40..=90).contains(&kb), "{kb} KB");
    // Drawn at this size, not made smaller: a line of one pixel is as dark as it was drawn.
    let pixels = Pixels::of(&shot.jpeg);
    let dark = pixels.count(|p| p.iter().all(|c| *c < 60));
    println!("dark pixels: {dark}");
    assert!(dark > 8000, "{dark} dark pixels of text");

    let large = ShotOptions {
        max_width: 1440,
        ..ShotOptions::default()
    };
    let shot = page.screenshot(&large).await.unwrap();
    assert_eq!((shot.width, shot.scale), (1440, 1.0));
    assert!(shot.notes.is_empty(), "{:?}", shot.notes);

    let began = Instant::now();
    let still = page.still(480).await.unwrap();
    println!("still: {} KB in {:?}", still.len() / 1024, began.elapsed());
    site::keep("still", &still);
    assert_eq!(Pixels::of(&still).size(), (480, 300));
}

#[tokio::test(flavor = "multi_thread")]
async fn a_whole_page_has_its_lazy_pictures_and_its_header_on_top() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    page.navigate(&format!("{url}/lazy")).await.unwrap();
    site::js(&page, "scrollTo(0, 1500)").await;
    let shot = page.screenshot(&whole()).await.unwrap();
    site::keep("lazy", &shot.jpeg);
    let pixels = Pixels::of(&shot.jpeg);
    // Header at the top and nowhere else, though the page was scrolled.
    let at = |y: f64| pixels.at(600.0 * shot.scale, y * shot.scale);
    assert!(near(at(20.0), BLUE), "{:?}", at(20.0));
    assert!(near(at(1520.0), WHITE), "{:?}", at(1520.0));
    // The last picture is 11000 px down and loads only when it is scrolled to.
    let last = pixels.at(50.0 * shot.scale, 11_010.0 * shot.scale);
    assert!(near(last, RED), "{last:?}");
    assert!(shot.notes.iter().all(|n| !n.contains("loading")));
    assert_eq!(site::js(&page, "scrollY").await, 1500);
}

#[tokio::test(flavor = "multi_thread")]
async fn a_page_too_tall_is_shown_in_parts() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    // Red to 30000, green below.
    page.navigate(&format!("{url}/tall")).await.unwrap();
    let shot = page.screenshot(&whole()).await.unwrap();
    println!(
        "tall page: {}x{}, {} KB, {:?}",
        shot.width,
        shot.height,
        shot.jpeg.len() / 1024,
        shot.notes
    );
    assert!(shot.height > 16_000 && shot.height <= 16_384);
    let pixels = Pixels::of(&shot.jpeg);
    assert!(near(pixels.at(100.0, f64::from(shot.height) - 10.0), RED));
    let note = shot.notes.iter().find(|n| n.contains("next part")).unwrap();
    let args = note.split("browser_screenshot ").nth(1).unwrap();
    let args: serde_json::Value = serde_json::from_str(args).unwrap();
    let clip: Rect = serde_json::from_value(args["clip"].clone()).unwrap();
    let next = ShotOptions {
        clip: Some(clip),
        ..whole()
    };
    let shot = page.screenshot(&next).await.unwrap();
    let pixels = Pixels::of(&shot.jpeg);
    let border = (30_000.0 - clip.y) * shot.scale;
    assert!(near(pixels.at(100.0, border - 10.0), RED));
    assert!(near(pixels.at(100.0, border + 10.0), GREEN));
}

#[tokio::test(flavor = "multi_thread")]
async fn an_element_is_pictured_alone() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    page.navigate(&format!("{url}/lazy")).await.unwrap();
    let r = page.probe_ref("#last").await.unwrap();
    let one = ShotOptions {
        r: Some(&r),
        ..ShotOptions::default()
    };
    let shot = page.screenshot(&one).await.unwrap();
    assert_eq!((shot.width, shot.height), (200, 100));
    assert_eq!(shot.what, "image");
    assert!(near(Pixels::of(&shot.jpeg).at(100.0, 50.0), RED));
}

#[tokio::test(flavor = "multi_thread")]
async fn a_picture_waits_a_moment_for_pictures_and_fonts() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    // Its picture comes after 500 ms, long after the script that adds it.
    page.navigate(&format!("{url}/slow?ms=500")).await.unwrap();
    let shot = page.screenshot(&ShotOptions::default()).await.unwrap();
    assert!(near(Pixels::of(&shot.jpeg).at(50.0, 50.0), RED));
    assert!(shot.notes.iter().all(|n| !n.contains("loading")));

    page.navigate(&format!("{url}/slow?ms=5000")).await.unwrap();
    let began = Instant::now();
    let shot = page.screenshot(&ShotOptions::default()).await.unwrap();
    assert!(began.elapsed() < Duration::from_millis(2500));
    let late = "1 picture was still loading after 1 s";
    assert!(shot.notes.iter().any(|n| n == late), "{:?}", shot.notes);

    page.navigate(&format!("{url}/font")).await.unwrap();
    let shot = page.screenshot(&ShotOptions::default()).await.unwrap();
    let late = "fonts were still loading after 1 s";
    assert!(shot.notes.iter().any(|n| n == late), "{:?}", shot.notes);
}

#[tokio::test(flavor = "multi_thread")]
async fn a_page_that_never_draws_ends_with_an_error() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    page.navigate(&format!("{url}/busy")).await.unwrap();
    tokio::time::sleep(Duration::from_millis(300)).await;
    let began = Instant::now();
    let e = page.screenshot(&ShotOptions::default()).await.unwrap_err();
    println!("busy page: {e} after {:?}", began.elapsed());
    assert_eq!(e.kind, Kind::TimedOut);
    assert!(began.elapsed() < Duration::from_millis(10_500));
}

#[tokio::test(flavor = "multi_thread")]
async fn devices_are_side_by_side_and_a_phones_page_fits() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    page.navigate(&format!("{url}/text")).await.unwrap();
    let look = |query: &str| {
        let Devices::One(view, name) = device(query) else {
            panic!("{query}")
        };
        Look {
            label: format!("{name} {}x{}", view.width, view.height),
            view,
        }
    };
    let looks = [look("desktop"), look("iphone 15"), look("ipad")];
    let began = Instant::now();
    let shot = page.looks(&looks, false).await.unwrap();
    println!(
        "3 devices: {}x{} {} KB in {:?}",
        shot.width,
        shot.height,
        shot.jpeg.len() / 1024,
        began.elapsed()
    );
    site::keep("devices", &shot.jpeg);
    assert!(shot.width.max(shot.height) <= 1500);
    assert_eq!(page.size().await.unwrap(), (1440, 900));
    let shot = page.looks(&looks[..2], true).await.unwrap();
    site::keep("devices-whole", &shot.jpeg);

    // A phone shows a page that is not made for it smaller: it is there from edge to edge.
    page.set_viewport(&looks[1].view).await.unwrap();
    page.navigate(&format!("{url}/wide")).await.unwrap();
    let shot = page.screenshot(&ShotOptions::default()).await.unwrap();
    site::keep("phone-wide", &shot.jpeg);
    assert_eq!((shot.width, shot.height), (786, 1704), "{:?}", shot.notes);
    let pixels = Pixels::of(&shot.jpeg);
    assert!(near(pixels.at(5.0, 40.0), RED) && near(pixels.at(780.0, 40.0), GREEN));
}

#[tokio::test(flavor = "multi_thread")]
async fn a_light_page_does_without() {
    let Some(Rig {
        page,
        url,
        hits,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    let light = Light {
        images: true,
        fonts: true,
        block: vec!["localhost".into()],
        ..Light::default()
    };
    page.set_light(&light).await.unwrap();
    page.navigate(&format!("{url}/light")).await.unwrap();
    assert_eq!(site::js(&page, "String(window.ran)").await, "undefined");
    assert!(hits.of("/red.svg") == 0 && hits.of("/other.js") == 0);
    page.set_light(&Light::default()).await.unwrap();
    page.navigate(&format!("{url}/light")).await.unwrap();
    assert_eq!(site::js(&page, "String(window.ran)").await, "yes");
    assert!(hits.of("/red.svg") == 1 && hits.of("/other.js") == 1);
}

#[tokio::test(flavor = "multi_thread")]
async fn files_are_shown_without_a_server_and_reach_nothing_else() {
    let Some(Rig {
        tabs,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    let dir = tempfile::tempdir().unwrap();
    std::fs::write(dir.path().join("secret.svg"), site::red_svg()).unwrap();
    let outside = format!("file://{}/secret.svg", dir.path().display());
    let index = format!(
        "<!doctype html><title>Render check</title><link rel=stylesheet href='css/a b.css'>\
         <div class=box></div><img id=in src=img/red.svg><img id=out src='{outside}'>\
         <iframe src='{outside}'></iframe><img src=img/none.png>\
         <script>console.error('broken on purpose'); fetch('{outside}').then(() => document.title = 'read it', () => {{}}); throw new Error('thrown')</script>"
    );
    let files = Files::from([
        ("index.html".into(), index.into_bytes()),
        (
            "css/a b.css".into(),
            b"body{margin:0}.box{width:100px;height:100px;background:#00f}#in{position:absolute;left:200px;top:0}#out{position:absolute;left:0;top:300px;width:100px;height:100px}".to_vec(),
        ),
        ("img/red.svg".into(), site::red_svg().into()),
    ]);
    let done = tabs
        .render(Render {
            files,
            width: Some(800),
            height: Some(600),
            delay: Duration::from_millis(200),
            ..Render::default()
        })
        .await
        .unwrap();
    site::keep("render", &done.shot.jpeg);
    println!("render: {:?} {:?}", done.errors, done.failed);
    assert_eq!((done.title.as_str(), done.tab), ("Render check", None));
    assert_eq!((done.shot.width, done.shot.height), (800, 600));
    let pixels = Pixels::of(&done.shot.jpeg);
    assert!(near(pixels.at(50.0, 50.0), BLUE), "the style");
    assert!(near(pixels.at(250.0, 50.0), RED), "the picture");
    assert!(!near(pixels.at(50.0, 350.0), RED), "a file outside");
    assert!(done.errors[0].contains("broken on purpose"));
    assert!(done.errors.iter().any(|e| e.contains("thrown")));
    assert_eq!(done.failed[0], "/img/none.png: 404, not among the files");
    assert_eq!(tabs.count(), 1);
}

async fn moving_box(page: &Page) -> f64 {
    site::js(
        page,
        "document.querySelector('.moving').getBoundingClientRect().left",
    )
    .await
    .as_f64()
    .unwrap()
}

#[tokio::test(flavor = "multi_thread")]
async fn motion_off_stands_still() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    page.navigate(&format!("{url}/motion")).await.unwrap();
    let reduced = "matchMedia('(prefers-reduced-motion: reduce)').matches";
    let (a, reduces) = (moving_box(&page).await, site::js(&page, reduced).await);
    tokio::time::sleep(Duration::from_millis(200)).await;
    assert!(moving_box(&page).await != a && reduces == false);
    // The document that is shown, and the next one.
    page.set_motion("off").await.unwrap();
    for _ in 0..2 {
        assert_eq!(site::js(&page, reduced).await, true);
        tokio::time::sleep(Duration::from_millis(100)).await;
        let a = moving_box(&page).await;
        tokio::time::sleep(Duration::from_millis(200)).await;
        assert_eq!(moving_box(&page).await, a);
        page.navigate(&format!("{url}/motion")).await.unwrap();
    }
    page.set_motion("page").await.unwrap();
    let a = moving_box(&page).await;
    tokio::time::sleep(Duration::from_millis(200)).await;
    assert!(moving_box(&page).await != a);
}
