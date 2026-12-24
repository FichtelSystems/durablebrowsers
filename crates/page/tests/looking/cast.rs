//! The live picture.

use std::time::{Duration, Instant};

use page::{Cast, Frame, Rect, ShotOptions};

use super::site::{Pixels, Rig, js, near, rig};
use super::{GREEN, RED, WHITE};

async fn next(cast: &mut Cast) -> Frame {
    tokio::time::timeout(Duration::from_secs(5), cast.next())
        .await
        .expect("a frame in time")
        .expect("a frame")
}

/// Takes frames until none comes for a while, and says how many came and which was the last.
async fn drain(cast: &mut Cast, quiet: Duration) -> (usize, Option<Frame>) {
    let (mut count, mut last) = (0, None);
    while let Ok(frame) = tokio::time::timeout(quiet, cast.next()).await {
        count += 1;
        last = frame;
    }
    (count, last)
}

async fn frames_in(cast: &mut Cast, span: Duration) -> usize {
    let end = tokio::time::Instant::now() + span;
    let mut count = 0;
    while tokio::time::timeout_at(end, cast.next()).await.is_ok() {
        count += 1;
    }
    count
}

#[tokio::test(flavor = "multi_thread")]
async fn a_page_that_stands_still_sends_nothing() {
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
    page.navigate(&format!("{url}/still")).await.unwrap();
    let began = Instant::now();
    let mut cast = tabs.cast(1280);
    let first = next(&mut cast).await;
    println!("first frame after {:?}", began.elapsed());
    assert_eq!((first.width, first.height), (1440, 900));
    assert_eq!(Pixels::of(&first.jpeg).size(), (1280, 800));
    assert!(near(Pixels::of(&first.jpeg).at(600.0, 600.0), RED));
    drain(&mut cast, Duration::from_millis(500)).await;
    assert_eq!(frames_in(&mut cast, Duration::from_secs(2)).await, 0);
    // And at once when it changes.
    js(&page, "document.body.style.background = 'green'").await;
    let began = Instant::now();
    let frame = next(&mut cast).await;
    println!("a change is shown after {:?}", began.elapsed());
    assert!(near(Pixels::of(&frame.jpeg).at(600.0, 600.0), GREEN));

    // Two widths at once: the wider for both; and the smaller again.
    let small = tabs.cast(480);
    drain(&mut cast, Duration::from_millis(500)).await;
    assert_eq!(
        Pixels::of(&small.latest().unwrap().jpeg).size(),
        (1280, 800)
    );
    cast.set_width(320);
    let (_, last) = drain(&mut cast, Duration::from_millis(700)).await;
    assert_eq!(Pixels::of(&last.unwrap().jpeg).size(), (480, 300));
}

#[tokio::test(flavor = "multi_thread")]
async fn a_moving_page_is_paced_by_who_watches() {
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
    page.navigate(&format!("{url}/busy-cast")).await.unwrap();
    let mut wide = tabs.cast(1280);
    next(&mut wide).await;
    let fast = frames_in(&mut wide, Duration::from_secs(2)).await;
    println!("wide: {} frames a second", fast / 2);
    assert!(fast > 12, "{fast} frames in 2 s");

    // Nobody takes one: Chrome goes on only every two seconds, two at a time.
    // Counted one by one: the numbers also count the frames of other tests.
    let mut last = wide.latest().unwrap().n;
    let mut missed = 0;
    let began = Instant::now();
    while began.elapsed() < Duration::from_secs(4) {
        tokio::time::sleep(Duration::from_millis(5)).await;
        let now = wide.latest().unwrap().n;
        missed += usize::from(now != last);
        last = now;
    }
    println!("nobody takes them: {missed} frames in 4 s");
    assert!((1..=8).contains(&missed), "{missed} frames");
    // What comes then is the newest, not the first that was missed.
    let newest = wide.latest().unwrap().n;
    assert!(next(&mut wide).await.n >= newest);
    drop(wide);

    let mut small = tabs.cast_slowly(640, Duration::from_millis(200));
    next(&mut small).await;
    frames_in(&mut small, Duration::from_secs(1)).await;
    let slow = frames_in(&mut small, Duration::from_secs(4)).await;
    println!("small: {slow} frames in 4 s");
    assert!((10..=21).contains(&slow), "{slow} frames in 4 s");
}

#[tokio::test(flavor = "multi_thread")]
async fn pictures_are_not_seen_in_it() {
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
    page.navigate(&format!("{url}/lazy")).await.unwrap();
    let mut cast = tabs.cast(1280);
    drain(&mut cast, Duration::from_millis(500)).await;
    let clip = |full_page| ShotOptions {
        full_page,
        clip: Some(Rect {
            x: 0.0,
            y: 0.0,
            width: 300.0,
            height: 50.0,
        }),
        ..ShotOptions::default()
    };
    let shots = async {
        for full_page in [false, true, false] {
            page.screenshot(&clip(full_page)).await.unwrap();
            page.still(480).await.unwrap();
        }
    };
    let watch = drain(&mut cast, Duration::from_millis(1500));
    let ((), (count, last)) = tokio::join!(shots, watch);
    println!("{count} frames for 6 pictures");
    // The page as it is, not the part that was pictured last.
    let last = last.expect("the page is sent again");
    let pixels = Pixels::of(&last.jpeg);
    assert_eq!(pixels.size(), (1280, 800));
    assert_eq!((last.width, last.height), (1440, 900));
    assert!(near(pixels.at(900.0, 20.0), super::BLUE) && near(pixels.at(900.0, 400.0), WHITE));
}

#[tokio::test(flavor = "multi_thread")]
async fn a_secret_is_not_seen_in_it() {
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
    page.navigate(&format!("{url}/still")).await.unwrap();
    let mut cast = tabs.cast(1280);
    drain(&mut cast, Duration::from_millis(500)).await;
    page.probe_secret();
    js(&page, "document.body.style.background = 'blue'").await;
    assert!(page.screenshot(&ShotOptions::default()).await.is_err());
    let hidden = tokio::time::timeout(Duration::from_secs(1), cast.next()).await;
    assert!(hidden.is_err() && cast.latest().is_none());
    // The next document is seen, and nothing of the last.
    let green = format!("{url}/green");
    let (gone, frame) = tokio::join!(page.navigate(&green), next(&mut cast));
    gone.unwrap();
    assert!(near(Pixels::of(&frame.jpeg).at(600.0, 600.0), GREEN));
    let shot = page.screenshot(&ShotOptions::default()).await.unwrap();
    assert!(near(Pixels::of(&shot.jpeg).at(600.0, 600.0), GREEN));
}

#[tokio::test(flavor = "multi_thread")]
async fn it_goes_with_the_selected_tab() {
    let Some(Rig {
        tabs,
        page,
        url,
        chrome,
        ..
    }) = rig().await
    else {
        return;
    };
    page.navigate(&format!("{url}/still")).await.unwrap();
    let mut cast = tabs.cast(1280);
    assert!(near(
        Pixels::of(&next(&mut cast).await.jpeg).at(600.0, 600.0),
        RED
    ));
    let (id, _) = tabs.open(None).await.unwrap();
    let other = tabs.selected();
    other.navigate(&format!("{url}/green")).await.unwrap();
    let (_, last) = drain(&mut cast, Duration::from_millis(700)).await;
    assert!(near(
        Pixels::of(&last.unwrap().jpeg).at(600.0, 600.0),
        GREEN
    ));
    tabs.close(&id).await.unwrap();
    let (_, last) = drain(&mut cast, Duration::from_millis(700)).await;
    assert!(near(Pixels::of(&last.unwrap().jpeg).at(600.0, 600.0), RED));
    drop(chrome);
    let end = tokio::time::timeout(Duration::from_secs(5), cast.next());
    assert!(end.await.expect("it ends with the browser").is_none());
}
