use cdp::fake::Reply;

use super::*;
use crate::Tabs;
use crate::tabs::tests::{Targets, tabs};

#[test]
fn a_name_is_made_safe() {
    for (name, want) in [
        ("report.pdf", "report.pdf"),
        ("../../x.txt", "x.txt"),
        (r"C:\Users\x\y.txt", "y.txt"),
        (r"..\..\evil:name.txt", "evil_name.txt"),
        ("", "file"),
        ("..", "file"),
        ("a\0b", "a_b"),
        ("con?.txt", "con_.txt"),
        ("NUL", "_NUL"),
        ("CON", "_CON"),
        ("con.tar.gz", "_con.tar.gz"),
        ("COM1", "_COM1"),
        ("lpt9.log", "_lpt9.log"),
        ("CONOUT$", "_CONOUT$"),
        ("console.txt", "console.txt"),
        ("com10.txt", "com10.txt"),
        ("trailing. . ", "trailing"),
        ("Straße.txt", "Straße.txt"),
    ] {
        assert_eq!(file_name(name), want, "{name:?}");
    }
    let long = file_name(&format!("{}.pdf", "x".repeat(300)));
    assert!(long.len() == 200 && long.ends_with("x.pdf"), "{long}");
    // Three bytes a letter: 90 of them are more than a name may have.
    let wide = file_name(&format!("{}.gz", "語".repeat(90)));
    assert!(
        (195..=200).contains(&wide.len()) && wide.ends_with("語.gz"),
        "{wide}"
    );
    let none = file_name(&format!("a.{}", "x".repeat(300)));
    assert_eq!(none.len(), 200);
}

fn give() -> Vec<File> {
    vec![File {
        name: "notes.txt".into(),
        bytes: b"hello".to_vec(),
    }]
}

/// Tabs whose first page has a file input `e1`, and the folder for its files.
async fn uploading() -> (Targets, Tabs, tempfile::TempDir) {
    let (all, tabs) = tabs().await;
    let page = tabs.selected();
    page.number(&page.root(), 11, "button \"File\"");
    all.fake
        .on("DOM.resolveNode", |_| json!({"object": {"objectId": "O"}}));
    all.fake.on(
        "Runtime.callFunctionOn",
        |_| json!({"result": {"objectId": "O"}}),
    );
    (all, tabs, tempfile::tempdir().unwrap())
}

#[tokio::test]
async fn an_error_of_the_disk_is_no_element_that_is_gone() {
    let (all, tabs, folder) = uploading().await;
    // A file where the folder would be.
    let taken = folder.path().join("taken");
    std::fs::write(&taken, "x").unwrap();
    tabs.uploads_to(taken);
    let page = tabs.selected();
    let e = page.upload(Some("e1"), give()).await.unwrap_err();
    assert!(
        e.kind == Kind::Browser && e.text.contains("to the disk") && !e.text.contains("gone"),
        "{e}"
    );
    tabs.uploads_to(folder.path().join("uploads"));
    all.fake.on("DOM.setFileInputFiles", |_| {
        Reply::Error("Could not find object with given id")
    });
    let e = page.upload(Some("e1"), give()).await.unwrap_err();
    assert_eq!(e.kind, Kind::StaleRef, "{e}");
}

#[tokio::test]
async fn the_files_of_a_tab_go_with_it() {
    let (_all, tabs, folder) = uploading().await;
    let uploads = folder.path().join("uploads");
    tabs.uploads_to(uploads.clone());
    let page = tabs.selected();
    page.upload(Some("e1"), give()).await.unwrap();
    let count = || std::fs::read_dir(&uploads).unwrap().count();
    assert_eq!(count(), 1);
    tabs.open(None).await.unwrap();
    tabs.close("t1").await.unwrap();
    assert_eq!(count(), 0);
}
