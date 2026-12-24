//! Tabs, waiting, files and downloads on a real Chrome. Does nothing without
//! `DURABLEBROWSERS_REAL_CHROME=1`.

mod chrome;
mod site;

use std::time::{Duration, Instant};

use page::{ClickOptions, DownloadState, File, Kind, Tabs, WaitFor};
use serde_json::{Value, json};
use site::{Site, open};

#[tokio::test]
async fn a_wait_costs_no_more_than_its_limit_and_says_what_is_there() {
    let site = open!("links");
    let limit = Duration::from_millis(800);
    let never = WaitFor::Address("/never".into());
    let waited = site.page.wait(&never, limit).await.unwrap();
    assert!(!waited.met && waited.waited <= limit + Duration::from_millis(100));
    let instead = waited.instead.unwrap();
    assert!(
        instead.starts_with("\"Links\" at http://localhost:"),
        "{instead}"
    );

    // A page whose script hangs answers nothing.
    site.js("setTimeout(() => $('hangs').click(), 50)").await;
    tokio::time::sleep(Duration::from_millis(100)).await;
    let any = WaitFor::Text(vec!["Never".into(), "choose a FILE".into()]);
    let began = Instant::now();
    let _ = site.page.wait(&any, limit).await;
    assert!(began.elapsed() <= limit + Duration::from_millis(200));
    tokio::time::sleep(Duration::from_secs(3)).await;
    let waited = site.page.wait(&any, limit).await.unwrap();
    assert_eq!(waited.found.as_deref(), Some("choose a FILE"));
}

#[tokio::test]
async fn a_click_that_starts_a_download_says_so() {
    let site = open!("links");
    let acted = site.click("#report").await.unwrap();
    assert!(!acted.navigated);
    let lines = site.page.take_notices();
    assert!(
        lines[0].starts_with("a download started: \"report.csv\" from localhost"),
        "{lines:?}"
    );
    let piece = site.tabs.read_download("d1", 0, 100).await.unwrap();
    assert_eq!(piece.bytes, b"a,b\n1,2\n");
    site.click("#device").await.unwrap();
    site.tabs.read_download("d2", 0, 1).await.unwrap();
    let list = site.tabs.downloads();
    assert_eq!(
        (list[1].name.as_str(), list[1].state),
        ("_CON.csv", DownloadState::Done)
    );
    let files: Vec<String> = std::fs::read_dir(site.folder.path().join("downloads"))
        .unwrap()
        .map(|f| f.unwrap().file_name().to_string_lossy().into_owned())
        .collect();
    assert_eq!(files.len(), 2);
    assert!(files.iter().all(|f| !f.contains('.')), "{files:?}");

    // An app's own link shows its address without a load, and is not waited for.
    let url = format!("{}/spa", site.url);
    site.page.navigate(&url).await.unwrap();
    let began = Instant::now();
    site.click("a[href='/spa/about']").await.unwrap();
    assert!(began.elapsed() < Duration::from_millis(700));
    assert_eq!(site.text("view").await, "About");
}

#[tokio::test]
async fn files_reach_an_input_a_chooser_and_a_button_that_opens_one() {
    let site = open!("links");
    let file = || {
        vec![File {
            name: "notes.txt".into(),
            bytes: b"hello from the daemon".to_vec(),
        }]
    };
    let opens = site.at("#opens").await;
    let done = site.page.upload(Some(&opens), file()).await.unwrap();
    assert_eq!(done.names, ["notes.txt"]);
    assert_eq!(site.out("-").await, "notes.txt: hello from the daemon");
    assert!(site.page.take_notices().is_empty());

    site.js("$('out').textContent = '-'").await;
    site.click("#opens").await.unwrap();
    assert!(site.page.take_notices()[0].contains("browser_upload without a ref"));
    site.page.upload(None, file()).await.unwrap();
    assert_eq!(site.out("-").await, "notes.txt: hello from the daemon");
    let e = site.page.upload(None, file()).await.unwrap_err();
    assert_eq!(e.kind, Kind::NotFound);

    let url = format!("{}/upload", site.url);
    site.page.navigate(&url).await.unwrap();
    let label = site.at("label").await;
    site.page.upload(Some(&label), file()).await.unwrap();
    assert!(site.click("button").await.unwrap().navigated);
    let sent = site.text("out").await;
    assert!(
        sent.contains("notes.txt") && sent.contains("hello from the daemon"),
        "{sent}"
    );
}

#[tokio::test]
async fn a_pop_up_is_a_tab_and_closes_itself() {
    let site = open!("popup");
    site.click("button").await.unwrap();
    let lines = site.page.take_notices();
    assert!(lines[0].starts_with("a new tab opened: t2"), "{lines:?}");
    site.tabs.select("t2").await.unwrap();
    let child = site.tabs.selected();
    let r = child.probe_ref("button").await.unwrap();
    assert!(r.starts_with("t2e"));
    child.click(&r, &ClickOptions::default()).await.unwrap();
    for _ in 0..40 {
        if site.tabs.selected().tab() == "t1" {
            break;
        }
        tokio::time::sleep(Duration::from_millis(50)).await;
    }
    assert_eq!(site.tabs.list().await.len(), 1);
    let crash = site.page.navigate("chrome://crash");
    let _ = tokio::time::timeout(Duration::from_secs(2), crash).await;
    let lost = tokio::time::timeout(Duration::from_secs(10), site.tabs.lost()).await;
    assert_eq!(lost.unwrap(), page::Lost::Crashed);
}

#[tokio::test]
async fn a_pop_up_that_greets_or_takes_over_is_a_tab() {
    let site = open!("leaves");
    let told = |page: &page::Page| page.take_notices().join("; ");
    site.click("#greets").await.unwrap();
    let end = Instant::now() + Duration::from_secs(5);
    let mut lines = String::new();
    while !lines.contains("opened with a dialog") {
        assert!(Instant::now() < end, "{lines:?}");
        tokio::time::sleep(Duration::from_millis(50)).await;
        lines += &told(&site.page);
    }
    site.tabs.select("t2").await.unwrap();
    let child = site.tabs.selected();
    assert_eq!(child.dialog().unwrap().message, "Hi");
    child.answer_dialog(true, None).await.unwrap();
    let greeted = WaitFor::Text(vec!["Greeted".into()]);
    let waited = child.wait(&greeted, Duration::from_secs(5)).await.unwrap();
    assert!(waited.met, "{waited:?}");

    // The last tab opens another in its place and closes itself.
    site.tabs.select("t1").await.unwrap();
    site.tabs.close("t2").await.unwrap();
    site.click("#opens").await.unwrap();
    site.tabs.select("t3").await.unwrap();
    site.tabs.close("t1").await.unwrap();
    let last = site.tabs.selected();
    let r = last.probe_ref("#moves").await.unwrap();
    last.click(&r, &ClickOptions::default()).await.unwrap();
    let end = Instant::now() + Duration::from_secs(5);
    while site.tabs.selected().tab() != "t4" {
        assert!(Instant::now() < end, "the new tab is not selected");
        tokio::time::sleep(Duration::from_millis(20)).await;
    }
    let next = site.tabs.selected();
    let shown = WaitFor::Address("/links".into());
    let waited = next.wait(&shown, Duration::from_secs(5)).await.unwrap();
    assert!(waited.met, "{waited:?}");
    let lost = tokio::time::timeout(Duration::from_millis(300), site.tabs.lost()).await;
    assert!(lost.is_err(), "{lost:?}");
}

#[tokio::test]
async fn a_session_comes_back_signed_in_and_where_it_was() {
    let site = open!("session");
    let name = site.at("[name=name]").await;
    site.page
        .type_text(&name, "Dana", true, true)
        .await
        .unwrap();
    assert_eq!(site.text("who").await, "Signed in as Dana");
    site.js("scrollTo(0, 2500)").await;
    site.tabs
        .open(Some(&format!("{}/keys", site.url)))
        .await
        .unwrap();
    let saved = site.tabs.save(&page::Saved::default()).await;
    assert_eq!((saved.tabs.len(), saved.selected), (2, 1));

    let chrome = chrome::Chrome::start().await;
    let tabs = Tabs::new(&chrome.conn, &chrome.target, None).await.unwrap();
    let remarks = tabs.restore(&saved).await;
    assert!(remarks.is_empty(), "{remarks:?}");
    assert_eq!(tabs.selected().tab(), "t2");
    tabs.select("t1").await.unwrap();
    let page = tabs.selected();
    let is = page.probe_js("[document.querySelector('h1').textContent, scrollY]");
    let is = is.await.unwrap();
    assert_eq!(is, json!(["Signed in as Dana", 2500]));
}

#[tokio::test]
async fn sessions_that_share_a_browser_have_their_own_tabs_and_downloads() {
    let site = open!("links");
    let browser = site.tabs.selected();
    let conn = site.conn().browser();
    let made: Value = conn
        .call("Target.createBrowserContext", json!({}))
        .await
        .unwrap();
    let context = made["browserContextId"].as_str().unwrap();
    let made: Value = conn
        .call(
            "Target.createTarget",
            json!({"url": "about:blank", "browserContextId": context}),
        )
        .await
        .unwrap();
    let target = made["targetId"].as_str().unwrap();
    let other = Tabs::new(site.conn(), target, Some(context)).await.unwrap();
    let folder = site.folder.path().join("other");
    other.downloads_to(folder).await.unwrap();
    let page = other.selected();
    let url = format!("{}/links", site.url);
    page.navigate(&url).await.unwrap();
    let link = page.probe_ref("#report").await.unwrap();
    page.click(&link, &ClickOptions::default()).await.unwrap();
    other.read_download("d1", 0, 10).await.unwrap();
    other.open(Some(&url)).await.unwrap();
    assert_eq!((other.list().await.len(), other.downloads().len()), (2, 1));
    assert_eq!(site.tabs.list().await.len(), 1);
    assert!(browser.take_notices().iter().all(|l| !l.contains("tab")));
}
