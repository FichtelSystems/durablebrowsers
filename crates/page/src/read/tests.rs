use super::*;
use crate::testing::{Site, site};
use crate::tree::tests::{Part, el, heading, text};

fn para(kids: impl Into<Vec<Part>>) -> Part {
    el("paragraph", "", kids)
}

fn link(url: &str, name: &str) -> Part {
    el("link", name, [text(name)]).with("url", url)
}

fn item(marker: &str, kids: impl Into<Vec<Part>>) -> Part {
    let mut all = vec![el("ListMarker", marker, [])];
    all.extend(kids.into());
    el("listitem", "", all)
}

fn page(kids: impl Into<Vec<Part>>) -> Part {
    el("RootWebArea", "", kids)
}

async fn showing(page: Part) -> Site {
    let site = site().await;
    let tree = page.tree();
    site.fake
        .on("Accessibility.getFullAXTree", move |_| tree.clone());
    site
}

async fn read(page: Part) -> Reading {
    let site = showing(page).await;
    site.page.read(&ReadOptions::default()).await.unwrap()
}

#[tokio::test]
async fn an_article_is_markdown_without_what_is_around_it() {
    let cell = |role: &str, says: &str| el(role, "", [text(says)]);
    let article = el(
        "article",
        "",
        [
            heading(1, "How it works"),
            para([
                text("It is "),
                el("strong", "", [text("quite")]),
                text(" simple, see "),
                link("https://x.test/doc (1)", "the [docs]"),
                text("."),
            ]),
            el(
                "list",
                "",
                [
                    item("1. ", [para([text("first")])]),
                    item(
                        "2. ",
                        [
                            para([text("second")]),
                            el("list", "", [item("◦ ", [text("nested")])]),
                        ],
                    ),
                ],
            ),
            el(
                "table",
                "",
                [
                    el(
                        "row",
                        "",
                        [cell("columnheader", "Name"), cell("columnheader", "Size")],
                    ),
                    el("row", "", [cell("cell", "a|b"), cell("cell", "12")]),
                    el("row", "", [cell("cell", "short")]),
                ],
            ),
            el("Pre", "", [text("go build\n```\ngo test\n")]),
            para([text("Use "), el("code", "", [text("-race")]), text(" too.")]),
            el(
                "blockquote",
                "",
                [para([text("said")]), para([text("twice")])],
            ),
            para([link("javascript:alert(1)", "no address")]),
        ],
    );
    let read = read(page([
        el(
            "banner",
            "",
            [
                heading(1, "Site"),
                el("navigation", "", [link("/a", "Home")]),
            ],
        ),
        el(
            "generic",
            "",
            [
                article,
                el(
                    "complementary",
                    "",
                    [heading(2, "Related"), para([text("Not this")])],
                ),
            ],
        ),
        el("contentinfo", "", [para([text("Copyright")])]),
    ]))
    .await;
    let wanted = [
        "# How it works",
        "It is **quite** simple, see [the \\[docs\\]](https://x.test/doc%20%281%29).",
        "1. first\n2. second\n   - nested",
        "| Name | Size |\n| --- | --- |\n| a\\|b | 12 |\n| short |  |",
        "````\ngo build\n```\ngo test\n````",
        "Use `-race` too.",
        "> said\n>\n> twice",
        "no address",
    ];
    assert_eq!(read.text, wanted.join("\n\n"));
    assert_eq!((read.source, read.page, read.pages), ("article", 1, 1));
}

#[tokio::test]
async fn the_main_content_is_found() {
    let main = read(page([
        el("navigation", "", [link("/", "Nav")]),
        el("main", "", [para([text("Body text here.")])]),
        para([text("Outside of the main, and much longer than the body text is, so that the landmark wins.")]),
    ]))
    .await;
    assert_eq!(
        (main.text.as_str(), main.source),
        ("Body text here.", "main landmark")
    );

    let (first, second) = (
        "A long first paragraph of the post, which has plenty to say about things.",
        "A second paragraph that goes on for a while longer than the first one did.",
    );
    let post = [
        heading(1, "Post"),
        para([text(first)]),
        para([text(second)]),
    ];
    let dense = read(page([
        el("generic", "", [link("/", "Home"), link("/b", "Blog")]),
        el("generic", "", [el("generic", "", post)]),
        el("generic", "", [para([text("Footer.")])]),
    ]))
    .await;
    assert_eq!(dense.source, "densest text block");
    assert_eq!(dense.text, format!("# Post\n\n{first}\n\n{second}"));

    let list = [item("• ", [link("/a", "A")]), item("• ", [link("/b", "B")])];
    let menu = read(page([el("list", "", list)])).await;
    assert_eq!(
        (menu.text.as_str(), menu.source),
        ("- [A](/a)\n- [B](/b)", "whole page")
    );
    assert_eq!(read(page([])).await.text, "");
}

#[tokio::test]
async fn a_reading_is_paged_between_blocks() {
    let paragraphs = (0..10).map(|i| para([text(&format!("{}{i}", "word ".repeat(10)))]));
    let site = showing(page([el("main", "", paragraphs.collect::<Vec<_>>())])).await;
    let at = |page| ReadOptions {
        page,
        max_chars: 130,
    };
    let mut words = 0;
    for page in 1..=5 {
        let read = site.page.read(&at(page)).await.unwrap();
        assert_eq!((read.page, read.pages), (page, 5));
        assert!(read.text.len() <= 130);
        words += read.text.split_whitespace().count();
    }
    assert_eq!(words, 110);
    let e = site.page.read(&at(9)).await.unwrap_err();
    assert!(e.text.contains("5 pages"), "{e}");
}

#[test]
fn a_block_longer_than_a_page_is_cut_where_it_can_be() {
    let code = format!("```\n{}\n```", ["line of code"; 30].join("\n"));
    let pages = paged(&[code], 100, "\n\n");
    assert!(pages.len() >= 4 && pages.iter().all(|p| p.len() <= 100));
    assert!(pages[1].starts_with("line of code\n"));
    // A page smaller than a character still ends.
    assert_eq!(paged(&["日本".into()], 1, ""), ["日", "本"]);
    assert_eq!(paged(&[], 10, ""), [""]);
}
