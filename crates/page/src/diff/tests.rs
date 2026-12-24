use super::*;
use crate::tree::tests::{Desk, Dice, Part, all, button, el, heading, link, text};

fn page(kids: impl Into<Vec<Part>>) -> Part {
    el("RootWebArea", "A page", [el("main", "", kids)])
}

/// A page with enough on it that a difference is shorter than all of it.
fn site(kids: impl Into<Vec<Part>>) -> Part {
    let menu: Vec<Part> = [
        "Home", "About", "Settings", "Help", "Contact", "Imprint", "Privacy",
    ]
    .iter()
    .zip(9000..)
    .map(|(name, id)| link(name).id(id))
    .collect();
    let mut all = vec![el("navigation", "", menu)];
    all.extend(kids.into());
    page(all)
}

fn between(before: &Part, after: &Part) -> Option<Text> {
    let mut desk = Desk::new();
    let before = desk.page(before);
    let after = desk.page(after);
    changes(&before, &after)
}

fn said(before: &Part, after: &Part) -> String {
    between(before, after).map_or_else(String::new, |t| t.text)
}

#[tokio::test]
async fn a_change_of_route_is_the_new_part_only() {
    let view = |name: &str, body: &str| site([heading(1, name), el("paragraph", "", [text(body)])]);
    let before = view("Home", "Welcome to the app.");
    assert_eq!(
        said(&before, &view("About", "This app never reloads.")),
        "changed:\n    - navigation\n+   - heading \"About\" [level=1]\n+   - paragraph: This app never reloads.\n"
    );
    assert_eq!(between(&before, &before), None);
}

#[tokio::test]
async fn a_menu_that_opens_is_the_menu() {
    let menu = |open: bool| {
        let mut kids = vec![
            heading(1, "Menu"),
            button("Options").with("expanded", open).id(1),
        ];
        if open {
            let item = |name| el("menuitem", name, []);
            kids.push(el("menu", "", [item("Profile"), item("Billing")]));
        }
        site(kids)
    };
    assert_eq!(
        said(&menu(false), &menu(true)),
        "changed:\n    - heading \"Menu\" [level=1]\n+   - button \"Options\" [expanded] [ref=e8]\n+   - menu\n\
         +     - menuitem \"Profile\" [ref=e9]\n+     - menuitem \"Billing\" [ref=e10]\n"
    );
}

#[tokio::test]
async fn a_click_that_changes_one_line_says_it_and_the_one_above() {
    let form = |on: bool| {
        site([
            el("textbox", "Name", []),
            el("checkbox", "Remember me", []).with("checked", on),
            button("Sign in"),
        ])
    };
    assert_eq!(
        said(&form(false), &form(true)),
        "changed:\n    - textbox \"Name\" [ref=e8]\n+   - checkbox \"Remember me\" [checked] [ref=e9]\n"
    );
}

#[tokio::test]
async fn what_moved_is_not_new_and_what_went_away_is_named_or_counted() {
    let list = |names: &str| {
        let items = names.chars().map(|c| link(&c.to_string()).id(c as i64));
        site([el("list", "", items.collect::<Vec<_>>())])
    };
    assert_eq!(said(&list("abcd"), &list("bcda")), "1 lines moved\n");
    assert_eq!(
        said(&list("abcd"), &list("ac")),
        "went away:\n  - link \"b\" [ref=e9]\n  - link \"d\" [ref=e11]\n"
    );
    assert_eq!(said(&list("abcdef"), &list("a")), "5 lines went away\n");
}

#[tokio::test]
async fn a_dialog_that_opens_is_said_first() {
    let shop = |open: bool| {
        let mut kids = vec![button("Buy")];
        if open {
            kids.push(el("dialog", "Cookies", [button("Accept")]));
        }
        site(kids)
    };
    let said = said(&shop(false), &shop(true));
    assert!(
        said.starts_with("a dialog opened: dialog \"Cookies\"\nchanged:\n"),
        "{said}"
    );
    assert!(said.contains("+     - button \"Accept\""), "{said}");
}

fn rows(count: usize, first: &str) -> Part {
    let row = |i: usize| {
        let name = if i == 0 {
            first.to_string()
        } else {
            format!("item {i}")
        };
        el(
            "listitem",
            "",
            [link(&name).id(i as i64 + 1), text(&format!("{i} EUR"))],
        )
    };
    el("list", "", (0..count).map(row).collect::<Vec<_>>())
}

#[tokio::test]
async fn much_change_is_shown_where_it_is_most() {
    let before = site([heading(1, "Results"), rows(2, "a"), text("page 1")]);
    let after = site([heading(1, "Found"), rows(60, "a"), text("page 2")]);
    let mut desk = Desk::new();
    let (before, after) = (desk.page(&before), desk.page(&after));
    let answer = changes(&before, &after).unwrap();
    let lines: Vec<&str> = answer.text.lines().collect();
    assert_eq!(
        lines[0],
        "much changed on the page (176 lines new or changed, 0 went away), most of it here:"
    );
    assert_eq!(
        lines[1], "      - listitem",
        "the line above, for the place"
    );
    assert!(
        lines[2..32].iter().all(|l| l.starts_with("+     ")),
        "{}",
        answer.text
    );
    assert_eq!(answer.more, 146);
    let next = answer.next;
    assert_eq!(
        lines[32],
        format!("… 146 more changed lines: browser_snapshot {{\"offset\": {next}}}")
    );
    // The heading above the list changed too, so that is where the rest begins.
    let whole = all(&after, Mode::Full);
    assert_eq!(
        whole.lines().nth(next),
        Some("  - heading \"Found\" [level=1]")
    );
    assert!(answer.text.len() < 2300);

    // Just under the limit the lines are all there.
    let few = said(&site([rows(2, "a")]), &site([rows(12, "a")]));
    assert!(
        few.starts_with("changed:\n") && few.matches("+ ").count() == 30,
        "{few}"
    );
}

#[tokio::test]
async fn a_row_on_top_of_equal_ones_is_one_change() {
    let table = |names: std::ops::Range<usize>| {
        let row = |i: usize| el("row", "", [el("cell", "", [text(&format!("cell {i}"))])]);
        site([el("table", "", names.map(row).collect::<Vec<_>>())])
    };
    assert_eq!(
        said(&table(1..400), &table(0..400)),
        "changed:\n    - table\n+     - row\n+       - cell: cell 0\n"
    );
    // Too many rows to compare each with each, and changes at both ends.
    let long = said(&table(3..2500), &table(0..2497));
    assert!(
        long.starts_with("changed:\n") && long.contains("6 lines went away"),
        "{long}"
    );
}

#[tokio::test]
async fn a_difference_is_never_longer_than_the_page() {
    let small = |name: &str| page([heading(1, name), button("Go").id(1)]);
    let mut desk = Desk::new();
    let before = desk.page(&page([
        button("Go").id(1),
        text("a"),
        button("b"),
        button("c"),
    ]));
    let after = desk.page(&small("New"));
    assert_eq!(
        changes(&before, &after).unwrap().text,
        all(&after, Mode::Full)
    );

    let mut dice = Dice(3);
    let mut before = desk.page(&small("New"));
    for _ in 0..500 {
        let count = dice.roll(12);
        let kids: Vec<Part> = (0..count)
            .map(|_| {
                let (kind, id) = (dice.roll(4), dice.roll(9) as i64 + 1);
                match kind {
                    0 => button(&format!("b{id}")).id(id),
                    1 => rows(dice.roll(20), &format!("r{id}")),
                    2 => heading(2, &format!("h{id}")),
                    _ => el("paragraph", "", [text(&format!("t{id}"))]),
                }
            })
            .collect();
        let after = desk.page(&page(kids));
        let whole = whole(&after).text;
        if let Some(changes) = changes(&before, &after) {
            assert!(changes.text.len() <= whole.len() || whole.is_empty());
        }
        before = after;
    }
}

#[test]
fn a_gap_too_long_for_the_table_is_held_by_what_is_there_once() {
    let keys = |of: &mut dyn Iterator<Item = u64>| of.map(|k| [k, k, 0]).collect::<Vec<Keys>>();
    let old = keys(&mut (0..3000u64).map(|i| if i % 3 == 0 { i } else { 1 }));
    let new = keys(
        &mut (0..3000u64)
            .map(|i| (i + 30) % 3000)
            .map(|i| if i % 3 == 0 { i } else { 1 }),
    );
    let pair = pairs(&old, &new);
    let right = pair.iter().enumerate().filter(|(n, o)| **o == Some(n + 30));
    assert!(right.count() > 2900);
    let paired: Vec<usize> = pair.into_iter().flatten().collect();
    assert!(paired.is_sorted());
}
