//! Animations, the first moments of a page, a watch and PDFs.

use std::time::{Duration, Instant};

use page::{Animate, How, PdfFrom, WatchLog, WatchOptions};

use super::site::{Pixels, Rig, js, keep, near, rig};
use super::{GREEN, RED};

fn on(r: &str, how: How) -> Animate<'_> {
    Animate {
        r: Some(r),
        act: "",
        how,
        separate: true,
    }
}

/// Where the red box of each picture begins, by the part of its width.
fn boxes(pictures: &[Vec<u8>], down: f64) -> Vec<f64> {
    let place = |jpeg: &Vec<u8>| {
        let pixels = Pixels::of(jpeg);
        let (w, h) = pixels.size();
        let x = pixels.first((f64::from(h) * down) as u32, RED);
        x.map_or(-1.0, |x| f64::from(x) / f64::from(w))
    };
    pictures.iter().map(place).collect()
}

#[tokio::test(flavor = "multi_thread")]
async fn an_animation_is_looked_at_part_by_part() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    let mut runs = Vec::new();
    for motion in ["page", "off"] {
        page.set_motion(motion).await.unwrap();
        page.navigate(&format!("{url}/menu")).await.unwrap();
        let r = page.probe_ref("button").await.unwrap();
        let seen = page.animate(&on(&r, How::Positions(vec![]))).await.unwrap();
        for animation in &seen.animations {
            println!("{animation}");
        }
        assert_eq!(seen.animations.len(), 2);
        let line = seen.animations[0].to_string();
        assert!(
            line.contains("300 ms ease-out on menu \"Options\""),
            "{line}"
        );
        assert_eq!((seen.pictures.len(), seen.lifted), (5, motion == "off"));
        assert_eq!(page.motion(), motion);
        runs.push(seen.pictures);
    }
    // Two runs give the same pictures, but for the edge of a moving box.
    for (i, (a, b)) in runs[0].iter().zip(&runs[1]).enumerate() {
        let (count, most) = Pixels::of(a).differs(&Pixels::of(b));
        if count > 0 {
            println!("picture {i}: {count} pixels differ, by {most} at most");
        }
        assert!(count < 1500, "picture {i}: {count} pixels, by {most}");
    }
    // It is closed at first and open at the end, 600 of 1440 to the right.
    let end = Pixels::of(&runs[0][4]);
    let (w, h) = end.size();
    let red = end.first(h / 5, RED).expect("the open menu");
    assert!(
        (f64::from(red) / f64::from(w) - 0.42).abs() < 0.03,
        "{red} of {w}"
    );
    assert!(boxes(&runs[0][..1], 0.2)[0] < 0.0);

    // In one strip, and the page moves again.
    let r = page.probe_ref("button").await.unwrap();
    let began = Instant::now();
    let strip = page
        .animate(&Animate {
            separate: false,
            ..on(&r, How::Positions(vec![]))
        })
        .await
        .unwrap();
    println!(
        "a strip of 5: {} KB in {:?}",
        strip.pictures[0].len() / 1024,
        began.elapsed()
    );
    keep("strip", &strip.pictures[0]);
    let (w, h) = Pixels::of(&strip.pictures[0]).size();
    assert!(w <= 1500 && h <= 1500);
}

#[tokio::test(flavor = "multi_thread")]
async fn motion_of_a_script_is_stepped() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    page.navigate(&format!("{url}/script")).await.unwrap();
    let r = page.probe_ref("button").await.unwrap();
    let how = How::Steps {
        every: Duration::from_millis(100),
        frames: 6,
    };
    let seen = page.animate(&on(&r, how)).await.unwrap();
    // 1000 px in 500 ms: each step is 200 of 1440.
    let places = boxes(&seen.pictures, 0.2);
    println!("{places:?}");
    for (i, place) in places.iter().enumerate() {
        let wanted = 200.0 * i as f64 / 1440.0;
        assert!((place - wanted).abs() < 0.04, "{i}: {place} for {wanted}");
    }
    let before = js(&page, "performance.now()").await.as_f64();
    tokio::time::sleep(Duration::from_millis(200)).await;
    assert!(js(&page, "performance.now()").await.as_f64() > before);
}

#[tokio::test(flavor = "multi_thread")]
async fn the_first_moments_of_a_page_are_seen() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    let early = page
        .navigate_early(&format!("{url}/early"), &[300, 2800])
        .await
        .unwrap();
    println!("shown {:?}, loaded {:?}", early.shown, early.loaded);
    let at = |i: usize| Pixels::of(early.shots[i].jpeg.as_ref().unwrap()).at(700.0, 700.0);
    assert!(near(at(0), RED) && near(at(1), GREEN));
    assert!(early.shown.unwrap() < early.loaded.unwrap());
    let sheet = early.sheet(1440).await.unwrap().unwrap();
    keep("early", &sheet);
}

#[tokio::test(flavor = "multi_thread")]
async fn a_video_is_followed_to_its_end() {
    let Some(Rig {
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    page.navigate(&format!("{url}/video")).await.unwrap();
    let ready = WatchLog::default();
    let until = WatchOptions {
        text: Some("clip ready".into()),
        limit: Some(Duration::from_secs(15)),
        ..WatchOptions::default()
    };
    page.follow(&until, &ready).await.unwrap();
    let state = ready.state();
    assert_eq!(state.ended.as_deref(), Some("text \"clip ready\" appeared"));

    let log = WatchLog::default();
    let r = page.probe_ref("video").await.unwrap();
    let options = WatchOptions {
        r: Some(r),
        ended: true,
        play: true,
        every: Some(Duration::from_millis(500)),
        ..WatchOptions::default()
    };
    page.follow(&options, &log).await.unwrap();
    let state = log.state();
    println!("{} {:?}", state.media.as_ref().unwrap(), state.moments);
    assert_eq!(state.ended.as_deref(), Some("the media ended"));
    assert!(state.frames >= 5 && !state.moments.is_empty(), "{state:?}");
    assert_eq!(log.frame(0).unwrap().width, 320);
    let sheet = log.sheet().await.unwrap().unwrap();
    keep("watch", &sheet);
}

#[tokio::test(flavor = "multi_thread")]
async fn a_pdf_is_drawn_page_by_page() {
    let Some(Rig {
        tabs,
        page,
        url,
        chrome: _chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    let e = tabs.pdf(PdfFrom::Tab, None).await.err().unwrap();
    assert!(e.text.contains("shows no PDF"), "{e}");
    let address = format!("{url}/two.pdf");
    let began = Instant::now();
    let both = |n: usize| Ok((1..=n).collect());
    let pdf = tabs.pdf(PdfFrom::Url(&address), Some(&both)).await.unwrap();
    println!("2 pages of a PDF in {:?}", began.elapsed());
    assert_eq!(
        (pdf.pages.len(), pdf.pictures.len(), tabs.count()),
        (2, 2, 1)
    );
    for ((number, jpeg), colour) in pdf.pictures.iter().zip([RED, GREEN]) {
        keep(&format!("pdf-{number}"), jpeg);
        let pixels = Pixels::of(jpeg);
        let (w, h) = pixels.size();
        let ratio = f64::from(h) / f64::from(w);
        assert!((ratio - 842.0 / 595.0).abs() < 0.05, "{w}x{h}");
        assert!(near(
            pixels.at(f64::from(w) / 2.0, f64::from(h) * 0.75),
            colour
        ));
        assert!(near(
            pixels.at(f64::from(w) / 2.0, f64::from(h) * 0.25),
            super::WHITE
        ));
    }
    page.navigate(&address).await.unwrap();
    let shown = tabs.pdf(PdfFrom::Tab, None).await.unwrap();
    assert_eq!((shown.pages.len(), shown.size), (2, pdf.size));
}
