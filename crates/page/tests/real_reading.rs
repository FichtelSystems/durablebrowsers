//! Reading pages in a real Chrome.

mod chrome;
mod reading;

use std::time::Instant;

use chrome::wanted;
use page::{FindOptions, Mode, Page, ReadOptions, SnapshotOptions, TranscriptOptions};
use reading::Browser;

async fn text(page: &Page) -> String {
    let o = SnapshotOptions::default();
    page.snapshot(&o).await.unwrap().text
}

fn recorded(name: &str) -> String {
    let texts = concat!(env!("CARGO_MANIFEST_DIR"), "/testdata/text");
    std::fs::read_to_string(format!("{texts}/{name}.txt")).unwrap()
}

/// A line's ref: the text after `[ref=` in the first line that has `part`.
fn ref_of(text: &str, part: &str) -> String {
    let line = text.lines().find(|l| l.contains(part)).expect(part);
    let begin = line.find("[ref=").expect("a ref") + 5;
    line[begin..].split(']').next().unwrap().to_string()
}

#[tokio::test(flavor = "multi_thread")]
async fn pages_are_read_as_they_were_recorded() {
    if !wanted() {
        return;
    }
    let browser = Browser::start().await;
    // Not those with a date or a file: these fields speak the language of the computer.
    for name in [
        "article",
        "menu",
        "spa",
        "frame",
        "frame-cross",
        "frame-inner",
        "inject-hidden",
        "shadow",
    ] {
        let page = browser.open(&format!("/{}", name.replace('-', "/"))).await;
        assert_eq!(
            text(&page).await,
            recorded(&format!("{name}.full")),
            "{name}"
        );
        let o = SnapshotOptions {
            mode: Mode::Interactive,
            ..SnapshotOptions::default()
        };
        let interactive = page.snapshot(&o).await.unwrap().text;
        assert_eq!(
            interactive,
            recorded(&format!("{name}.interactive")),
            "{name}"
        );
    }
}

#[tokio::test(flavor = "multi_thread")]
async fn a_frame_of_another_site_is_a_part_of_its_page() {
    if !wanted() {
        return;
    }
    let browser = Browser::start().await;
    let page = browser.open("/frame/cross").await;
    let whole = text(&page).await;
    let frame = ref_of(&whole, "iframe \"Contact form\"");
    let o = SnapshotOptions {
        part: Some(frame),
        ..SnapshotOptions::default()
    };
    let alone = page.snapshot(&o).await.unwrap().text;
    assert!(
        alone.starts_with("- iframe") && alone.contains("button \"Send\""),
        "{alone}"
    );
    let found = page
        .find(&FindOptions {
            text: "send".into(),
            ..FindOptions::default()
        })
        .await
        .unwrap();
    let send = ref_of(&whole, "button \"Send\"");
    assert_eq!(found.lines, [format!("button \"Send\" [ref={send}]")]);
}

#[tokio::test(flavor = "multi_thread")]
async fn an_article_is_read_without_its_furniture() {
    if !wanted() {
        return;
    }
    let browser = Browser::start().await;
    let page = browser.open("/article").await;
    let read = page.read(&ReadOptions::default()).await.unwrap();
    assert_eq!((read.source, read.pages), ("article", 1));
    let first = format!(
        "Read [the first item]({}/list/1) for the long version",
        browser.site
    );
    for part in [
        "# Why builds are slow",
        "A build is **slow** when it does the same work twice.",
        &first,
        "- wall time\n- cache hits\n  - local\n  - remote",
        "1. measure\n2. change one thing",
        "| Step | Seconds |\n| --- | --- |\n| compile | 41 |\n| test | 112 |",
        "```\ngo build ./...\ngo test -race ./...\n```",
        "Pass `-count=1` to skip the test cache.",
    ] {
        assert!(read.text.contains(part), "{part}\nis not in\n{}", read.text);
    }
    for gone in ["Gazette", "Front page", "Advertisement", "Copyright"] {
        assert!(!read.text.contains(gone), "{gone}");
    }
}

#[tokio::test(flavor = "multi_thread")]
async fn changes_are_the_new_part_and_a_new_page_is_whole() {
    if !wanted() {
        return;
    }
    let browser = Browser::start().await;
    let page = browser.open("/spa").await;
    text(&page).await;
    browser
        .script(
            &page,
            "document.querySelector('a[href=\"/spa/about\"]').click()",
        )
        .await;
    let route = page.changes().await.unwrap().text;
    assert!(route.contains("heading \"About\" [level=1]"), "{route}");
    assert!(route.contains("This app never reloads."), "{route}");
    assert!(!route.contains("Welcome"), "{route}");
    assert!(route.len() <= text(&page).await.len(), "{route}");
    assert_eq!(
        page.changes().await.unwrap().text,
        "nothing changed on the page\n"
    );

    // One field of a long page.
    page.navigate(&format!("{}/form", browser.site))
        .await
        .unwrap();
    let new = page.changes().await.unwrap().text;
    assert!(
        new.starts_with("- main\n  - heading \"Order\" [level=1]\n"),
        "{new}"
    );
    browser
        .script(&page, "document.querySelector('[type=checkbox]').click()")
        .await;
    let click = page.changes().await.unwrap().text;
    assert!(
        click.starts_with("changed:\n") && click.lines().count() == 3,
        "{click}"
    );
    assert!(click.contains("[checked]"), "{click}");
}

#[tokio::test(flavor = "multi_thread")]
async fn a_long_list_is_cut_found_in_and_compared() {
    if !wanted() {
        return;
    }
    let browser = Browser::start().await;
    let page = browser.open("/list").await;
    let began = Instant::now();
    let first = page.snapshot(&SnapshotOptions::default()).await.unwrap();
    println!("3000 rows from Chrome: {:?}", began.elapsed());
    let end = first.text.lines().last().unwrap();
    println!("{end}");
    assert!(first.more > 1000 && end.contains(&format!("{{\"offset\": {}}}", first.next)));
    let o = SnapshotOptions {
        offset: first.next,
        max_chars: 1 << 30,
        ..SnapshotOptions::default()
    };
    let rest = page.snapshot(&o).await.unwrap();
    assert!(rest.more == 0 && rest.text.contains("link \"Item 2999\""));

    let found = page
        .find(&FindOptions {
            text: "item 14".into(),
            role: "link".into(),
            limit: 0,
        })
        .await
        .unwrap();
    assert_eq!((found.lines.len(), found.total), (10, 111));

    browser
        .script(
            &page,
            "document.querySelector('ul').insertAdjacentHTML('afterbegin', '<li><a href=/new>New</a></li>')",
        )
        .await;
    let one = page.changes().await.unwrap().text;
    assert!(
        one.contains("link \"New\"") && one.lines().count() == 4,
        "{one}"
    );
    browser
        .script(
            &page,
            "for (const a of document.querySelectorAll('a')) a.textContent += '!'",
        )
        .await;
    let all = page.changes().await.unwrap().text;
    assert!(all.starts_with("much changed") && all.len() < 2500, "{all}");
    assert!(
        all.contains("more changed lines: browser_snapshot {\"offset\": "),
        "{all}"
    );
}

#[tokio::test(flavor = "multi_thread")]
async fn captions_are_a_transcript() {
    if !wanted() {
        return;
    }
    let browser = Browser::start().await;
    let page = browser.open("/captions").await;
    let o = |track: &str| TranscriptOptions {
        track: track.into(),
        ..TranscriptOptions::default()
    };
    let english = page.transcript(&o("en")).await.unwrap().unwrap();
    assert_eq!(
        english.text,
        "[00:00:01] Hello there\n[01:02:05] Two lines of & one cue"
    );
    let shown = page.transcript(&o("")).await.unwrap().unwrap();
    assert_eq!(
        (shown.text.as_str(), shown.track.as_str()),
        ("[00:00:02] Hallo", "Deutsch (de)")
    );
    let bare = browser.open("/menu").await;
    assert_eq!(bare.transcript(&o("")).await.unwrap(), None);
}
