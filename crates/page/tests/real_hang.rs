//! A page whose script never ends, on a real Chrome.

mod chrome;
mod site;

use std::time::{Duration, Instant};

use page::SnapshotOptions;
use site::{Site, open};

const LOOP: &str = "setTimeout(() => { while (true) {} }, 20); 1";

#[tokio::test(flavor = "multi_thread")]
async fn a_page_that_hangs_is_left_for_the_next_one_at_once() {
    let site = open!("session");
    let page = &site.page;
    assert!(!page.hangs(Duration::from_secs(1)).await);
    page.probe_js(LOOP).await.unwrap();
    tokio::time::sleep(Duration::from_millis(200)).await;
    assert!(page.hangs(Duration::from_secs(1)).await);
    let began = Instant::now();
    page.navigate(&format!("{}/keys", site.url)).await.unwrap();
    println!("left after {:?}", began.elapsed());
    assert!(began.elapsed() < Duration::from_secs(5));
    let text = page.snapshot(&SnapshotOptions::default()).await.unwrap();
    assert!(text.text.contains("Nothing pressed."));
}

#[tokio::test(flavor = "multi_thread")]
async fn a_script_without_an_end_is_stopped_and_its_page_stays() {
    let site = open!("session");
    let page = &site.page;
    page.probe_js(LOOP).await.unwrap();
    tokio::time::sleep(Duration::from_millis(200)).await;
    assert!(page.stop_script().await);
    let text = page.snapshot(&SnapshotOptions::default()).await.unwrap();
    assert!(text.text.contains("Signed out"), "{}", text.text);
}
