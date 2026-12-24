use super::*;
use crate::Kind;
use crate::testing::site;
use crate::tree::tests::{Desk, Part, button, el, heading, link, text};

fn people() -> Part {
    let row = |name: &str| el("listitem", "", [text(name), el("button", "Edit", [])]);
    el(
        "RootWebArea",
        "",
        [
            heading(2, "Alice"),
            el("list", "", [row("Alice Smith"), row("Bob Jones")]),
            heading(2, "Billing"),
            button("Pay"),
            link("Pay later"),
            el("textbox", "Street address", []).holding("Main road"),
            el("generic", "", [text("Add"), text("to"), text("basket")]).with("focusable", true),
            el("paragraph", "", [text("Total: 42 EUR")]),
        ],
    )
}

fn search(text: &str, role: &str) -> Found {
    let o = FindOptions {
        text: text.into(),
        role: role.into(),
        limit: 0,
    };
    Desk::new().page(&people()).search(&o)
}

#[tokio::test]
async fn elements_are_found_by_text_and_role() {
    let edit = search("EDIT", "");
    assert_eq!(
        edit.text(),
        "button \"Edit\" [ref=e1] (in \"Alice Smith\")\nbutton \"Edit\" [ref=e2] (in \"Bob Jones\")\n"
    );
    // A name that is there once needs no place.
    let pay = search("pay", "").lines;
    assert_eq!(
        pay,
        ["button \"Pay\" [ref=e3]", "link \"Pay later\" [ref=e4]"]
    );
    assert_eq!(search("pay", "link").lines, ["link \"Pay later\" [ref=e4]"]);
    assert_eq!(
        search("main road", "").lines,
        ["textbox \"Street address\" [ref=e5]"]
    );
    assert_eq!(search("", "Button").total, 3);
    assert_eq!(
        search("", "heading").lines,
        ["heading \"Alice\"", "heading \"Billing\""]
    );
    // Over the element's own children, also when they are pieces of one word.
    for text in ["add to basket", "addto bas"] {
        assert_eq!(search(text, "").lines, ["generic [ref=e6]"], "{text}");
    }
}

#[tokio::test]
async fn a_limit_says_how_many_more() {
    let o = FindOptions {
        role: "button".into(),
        limit: 1,
        ..FindOptions::default()
    };
    let found = Desk::new().page(&people()).search(&o);
    assert_eq!(found.total, 3);
    assert!(found.text().ends_with("… 2 more: narrow it\n"));

    let site = site().await;
    let e = site.page.find(&FindOptions::default()).await.unwrap_err();
    assert_eq!(e.kind, Kind::Argument);
}

#[tokio::test]
async fn nothing_found_says_what_is_nearest() {
    let typo = search("Pay latre", "link");
    assert_eq!(typo.total, 0);
    assert!(
        typo.text()
            .starts_with("nothing found; nearest:\nlink \"Pay later\" [ref=e4]\n"),
        "{}",
        typo.text()
    );
    // The same name under another role, and another name under the same.
    assert_eq!(
        search("pay later", "button").nearest[0],
        "link \"Pay later\" [ref=e4]"
    );
    let field = search("Postcode", "textbox").nearest;
    assert_eq!(field, ["textbox \"Street address\" [ref=e5]"]);
    // A text that is there but that nobody can operate.
    assert_eq!(search("total", "").nearest, ["paragraph: Total: 42 EUR"]);
    assert_eq!(
        search("", "slider").text(),
        "nothing found; the page has 3 button, 1 generic, 1 link, 1 textbox\n"
    );
    let empty = Desk::new().page(&el("RootWebArea", "", []));
    let o = FindOptions {
        text: "a".into(),
        ..FindOptions::default()
    };
    assert_eq!(
        empty.search(&o).text(),
        "nothing found: browser_snapshot shows what the page has\n"
    );
}
