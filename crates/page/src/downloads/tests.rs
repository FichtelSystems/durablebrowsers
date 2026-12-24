use std::path::PathBuf;
use std::time::Duration;

use serde_json::json;
use tokio::time::Instant;

use super::{DownloadState, MAX_DOWNLOADS, host_of};
use crate::tabs::Tabs;
use crate::tabs::tests::{Targets, tabs};
use crate::{ClickOptions, Kind};

struct Folder(tempfile::TempDir);

impl Folder {
    fn path(&self) -> PathBuf {
        self.0.path().join("downloads")
    }
}

async fn downloading() -> (Targets, Tabs, Folder) {
    let (all, tabs) = tabs().await;
    let folder = Folder(tempfile::tempdir().unwrap());
    tabs.downloads_to(folder.path()).await.unwrap();
    let told = &all.fake.calls_of("Browser.setDownloadBehavior")[0];
    assert_eq!(told["behavior"], "allowAndName");
    (all, tabs, folder)
}

fn guid(n: usize) -> String {
    format!("0000-guid-{n:04}")
}

fn begins(all: &Targets, n: usize, name: &str) {
    all.fake.emit(
        "",
        "Browser.downloadWillBegin",
        json!({"frameId": "T0", "guid": guid(n), "url": "https://files.test/f", "suggestedFilename": name}),
    );
}

fn comes(all: &Targets, n: usize, bytes: usize, state: &str) {
    all.fake.emit(
        "",
        "Browser.downloadProgress",
        json!({"guid": guid(n), "receivedBytes": bytes, "totalBytes": bytes, "state": state}),
    );
}

async fn until(what: impl Fn() -> bool) {
    let end = Instant::now() + Duration::from_secs(5);
    while !what() {
        assert!(Instant::now() < end, "it did not come");
        tokio::time::sleep(Duration::from_millis(2)).await;
    }
}

#[tokio::test]
async fn a_download_is_read_in_parts_by_its_safe_name() {
    let (all, tabs, folder) = downloading().await;
    std::fs::write(folder.path().join(guid(1)), "secret=hunter2 done").unwrap();
    begins(&all, 1, r"..\CON.txt");
    comes(&all, 1, 19, "completed");
    until(|| {
        tabs.downloads()
            .first()
            .is_some_and(|d| d.state == DownloadState::Done)
    })
    .await;
    let download = &tabs.downloads()[0];
    assert_eq!(
        (
            download.name.as_str(),
            download.host.as_str(),
            download.size
        ),
        ("_CON.txt", "files.test", 19)
    );
    let lines = tabs.selected().take_notices();
    assert!(
        lines[0].starts_with(r#"a download started: "_CON.txt" from files.test"#),
        "{lines:?}"
    );
    let piece = tabs.read_download("d1", 0, 7).await.unwrap();
    assert_eq!(
        (piece.bytes.as_slice(), piece.next),
        (&b"secret="[..], Some(7))
    );
    tabs.0.book.hold("hunter2");
    let piece = tabs.read_download("d1", 7, 100).await.unwrap();
    assert_eq!(
        (String::from_utf8(piece.bytes).unwrap(), piece.next),
        ("•••• done".into(), None)
    );
    let e = tabs.read_download("d1", 50, 1).await.unwrap_err();
    assert_eq!(e.kind, Kind::Argument);
    let e = tabs.read_download("d2", 0, 1).await.unwrap_err();
    assert_eq!(e.kind, Kind::NotFound);
}

#[tokio::test]
async fn no_piece_of_a_download_shows_a_part_of_a_secret() {
    let (all, tabs, folder) = downloading().await;
    let whole = "größe=hunter2-secret; pin=042; größe=ü";
    std::fs::write(folder.path().join(guid(1)), whole).unwrap();
    begins(&all, 1, "f.txt");
    comes(&all, 1, whole.len(), "completed");
    until(|| !tabs.downloads().is_empty()).await;
    tabs.0.book.hold("hunter2-secret");
    tabs.0.book.hold("042");
    for most in 1..whole.len() {
        let (mut at, mut all) = (0, Vec::new());
        loop {
            let piece = tabs.read_download("d1", at, most).await.unwrap();
            let text = String::from_utf8_lossy(&piece.bytes);
            // A letter of two bytes is whole once a piece has room for it.
            assert!(
                most < 2 || !text.contains('\u{fffd}'),
                "{most} at {at}: {text}"
            );
            all.extend(piece.bytes);
            let Some(next) = piece.next else { break };
            assert!(next > at);
            at = next;
        }
        let text = String::from_utf8(all).unwrap();
        let bare = text.replace('•', "");
        assert_eq!(bare, "größe=; pin=; größe=ü", "in pieces of {most}");
    }
}

#[tokio::test]
async fn a_download_beside_others_writes_over_none() {
    let (all, tabs, folder) = downloading().await;
    std::fs::write(folder.path().join(guid(1)), "new").unwrap();
    begins(&all, 1, "report.pdf");
    comes(&all, 1, 3, "completed");
    until(|| !tabs.downloads().is_empty()).await;
    let there = tempfile::tempdir().unwrap();
    let there = there.path();
    let read = |name: &str| std::fs::read_to_string(there.join(name)).unwrap();
    std::fs::write(there.join("report.pdf"), "mine").unwrap();
    // One that leads nowhere is there too, and nothing is written where it leads.
    #[cfg(unix)]
    std::os::unix::fs::symlink(there.join("elsewhere"), there.join("report (3).pdf")).unwrap();
    #[cfg(not(unix))]
    std::fs::write(there.join("report (3).pdf"), "mine").unwrap();
    for (to, name) in [
        ("report.pdf", "report (2).pdf"),
        ("report.pdf", "report (4).pdf"),
        ("LICENSE", "LICENSE"),
        ("LICENSE", "LICENSE (2)"),
    ] {
        let saved = tabs.save_download_beside("d1", &there.join(to)).await;
        assert_eq!(saved.unwrap(), (there.join(name), 3));
        assert_eq!(read(name), "new");
    }
    assert_eq!(read("report.pdf"), "mine");
    assert!(!there.join("elsewhere").exists());
    // A file that the agent names is written over.
    let saved = tabs.save_download("d1", &there.join("report.pdf")).await;
    assert_eq!((saved.unwrap(), read("report.pdf")), (3, "new".into()));
}

#[tokio::test]
async fn the_oldest_downloads_make_room_for_newer_ones() {
    let (all, tabs, folder) = downloading().await;
    for n in 0..MAX_DOWNLOADS + 3 {
        begins(&all, n, "f.txt");
    }
    // None of them came to an end.
    until(|| all.fake.calls_of("Browser.cancelDownload").len() == 3).await;
    assert_eq!(tabs.downloads().len(), MAX_DOWNLOADS);
    let lines = tabs.selected().take_notices();
    let refused = "3 downloads were refused: at most 20 come at once";
    assert!(lines.contains(&refused.to_string()), "{lines:?}");

    std::fs::write(folder.path().join(guid(1)), "x").unwrap();
    comes(&all, 1, 1, "completed");
    begins(&all, 30, "new.txt");
    until(|| tabs.downloads().last().is_some_and(|d| d.id == "d21")).await;
    let ids: Vec<String> = tabs.downloads().into_iter().map(|d| d.id).collect();
    assert_eq!((ids.len(), &*ids[0], &*ids[1]), (MAX_DOWNLOADS, "d1", "d3"));
    assert!(!folder.path().join(guid(1)).exists());
    let e = tabs.read_download("d2", 0, 1).await.unwrap_err();
    assert!(
        e.kind == Kind::NotFound && e.text.contains("made room"),
        "{e}"
    );
}

#[tokio::test]
async fn only_a_download_that_never_fits_is_canceled() {
    let (all, tabs, folder) = downloading().await;
    let path = |n| folder.path().join(guid(n));
    begins(&all, 1, "one.bin");
    std::fs::write(path(1), [0; 600]).unwrap();
    comes(&all, 1, 600, "completed");
    begins(&all, 2, "two.bin");
    std::fs::write(path(2), [0; 500]).unwrap();
    comes(&all, 2, 500, "inProgress");
    until(|| !path(1).exists()).await;
    comes(&all, 2, 500, "completed");
    begins(&all, 3, "huge.bin");
    std::fs::write(path(3), [0; 10]).unwrap();
    comes(&all, 3, 1001, "inProgress");
    until(|| all.fake.calls_of("Browser.cancelDownload").len() == 1).await;
    comes(&all, 3, 1001, "canceled");
    until(|| !path(3).exists()).await;
    let states: Vec<_> = tabs.downloads().iter().map(|d| d.state).collect();
    assert_eq!(states, [DownloadState::Done, DownloadState::TooBig]);
    assert!(path(2).exists());
    let e = tabs.read_download("d3", 0, 1).await.unwrap_err();
    assert_eq!(e.kind, Kind::Refused);
}

#[tokio::test]
async fn a_download_that_still_comes_is_waited_for_a_moment() {
    let (all, tabs, _folder) = downloading().await;
    begins(&all, 1, "slow.bin");
    comes(&all, 1, 10, "inProgress");
    until(|| tabs.downloads().first().is_some_and(|d| d.size == 10)).await;
    let e = tabs.read_download("d1", 0, 1).await.unwrap_err();
    assert_eq!(e.kind, Kind::TimedOut);
    assert!(e.text.contains("still coming (10 of 10 bytes)"), "{e}");
}

#[tokio::test]
async fn a_click_on_a_link_answers_with_the_download_it_began() {
    let (all, tabs, _folder) = downloading().await;
    let page = tabs.selected();
    page.number(&page.root(), 11, "link \"Report\"");
    all.fake
        .on("DOM.resolveNode", |_| json!({"object": {"objectId": "O"}}));
    all.fake.on("Runtime.callFunctionOn", |_| {
        json!({"result": {"value": {
            "state": "ok", "points": [[20, 30]], "box": [10, 20, 20, 20], "link": "https://shop.test/report.csv",
        }}})
    });
    let late = all.clone();
    all.fake.on("Input.dispatchMouseEvent", move |call| {
        if call.params["type"] == "mouseReleased" {
            let late = late.clone();
            // Well after the moment in which a page would begin to load.
            std::thread::spawn(move || {
                std::thread::sleep(Duration::from_millis(250));
                begins(&late, 1, "report.csv");
            });
        }
        json!({})
    });
    let acted = page.click("e1", &ClickOptions::default()).await.unwrap();
    assert!(!acted.navigated);
    let lines = page.take_notices();
    assert!(lines[0].contains("report.csv"), "{lines:?}");
}

#[test]
fn a_download_is_from_a_host() {
    for (url, want) in [
        ("https://files.example:8443/a/b.csv?x=1", "files.example"),
        ("https://u:p@files.example/a", "files.example"),
        ("blob:https://app.example/uuid", "app.example"),
        ("data:text/plain,hi", "this page"),
        ("blob:null/uuid", "this page"),
        ("", "unknown"),
    ] {
        assert_eq!(host_of(url), want, "{url}");
    }
}
