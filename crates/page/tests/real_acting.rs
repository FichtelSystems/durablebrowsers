//! Acting on a real Chrome. Does nothing without `DURABLEBROWSERS_REAL_CHROME=1`.

mod chrome;
mod site;

use std::time::{Duration, Instant};

use page::{
    Acted, Button, ClickOptions, Direction, Drag, Error, Kind, Modifier, Point, Scroll, WaitFor,
    Wheel,
};
use site::{Site, field, open};

/// The text of a call that an error names: `browser_click {"ref":"e7"}`.
fn call<'a>(e: &'a Error, tool: &str) -> &'a str {
    let at = e.text.find(&format!("{tool} {{")).expect(&e.text);
    let end = e.text[at..].find('}').expect(&e.text);
    &e.text[at + tool.len() + 1..=at + end]
}

fn ref_in(call: &str) -> String {
    let args: serde_json::Value = serde_json::from_str(call).expect(call);
    args["ref"].as_str().expect(call).to_string()
}

#[tokio::test]
async fn an_error_says_the_call_that_helps_and_it_helps() {
    let site = open!("cookies");
    let e = site.click("#buy, main button").await.unwrap_err();
    assert_eq!(e.kind, Kind::Covered, "{e}");
    assert!(
        e.text.contains("is covered by dialog \"Cookies\" [ref="),
        "{e}"
    );
    let closer = ref_in(call(&e, "browser_click"));
    let o = ClickOptions::default();
    site.page.click(&closer, &o).await.unwrap();
    site.click("#buy, main button").await.unwrap();
    assert_eq!(site.text("status").await, "Bought.");

    site.page
        .navigate(&format!("{}/menu", site.url))
        .await
        .unwrap();
    let e = site.click("a[href='/menu/profile']").await.unwrap_err();
    assert_eq!(e.kind, Kind::Hidden, "{e}");
    assert!(e.text.contains("button \"Options\""), "{e}");
    let opener = ref_in(call(&e, "browser_click"));
    site.page.click(&opener, &o).await.unwrap();
    site.click("a[href='/menu/profile']").await.unwrap();
}

#[tokio::test]
async fn an_element_is_brought_from_under_what_stays_in_place() {
    let site = open!("ready");
    for (id, before) in [
        ("deep", "scrollTo(0, 0)"),
        ("low", "scrollTo(0, 0)"),
        // Under the header, under the footer, and under the bar of its own box.
        ("low", "scrollTo(0, low.offsetTop - 50)"),
        ("low", "scrollTo(0, low.offsetTop - innerHeight + 100)"),
        (
            "deep",
            "scrollTo(0, 0); box.scrollTop = deep.offsetTop - 20",
        ),
    ] {
        site.js(before).await;
        let acted = site.click(&format!("#{id}")).await.unwrap();
        assert_eq!(acted.via, None);
        assert_eq!(site.text("out").await, format!("clicked {id}"));
    }
}

#[tokio::test]
async fn an_element_is_hit_where_it_is_free() {
    let site = open!("ready");
    site.click("#under").await.unwrap();
    assert_eq!(site.text("out").await, "clicked under");
    let boxes = site
        .js("document.getElementById('wrapped').getClientRects().length")
        .await;
    assert_eq!(boxes, 2, "the link does not wrap: the test proves nothing");
    site.click("#wrapped").await.unwrap();
    assert_eq!(site.text("out").await, "clicked wrapped");
}

#[tokio::test]
async fn a_hidden_input_is_clicked_through_its_own_control() {
    let site = open!("ready");
    let acted = site.click("#toggle").await.unwrap();
    assert!(acted.via.is_some());
    assert_eq!(site.text("out").await, "toggled true");
    let r = site.at("#toggle").await;
    site.page.fill(&[field(&r, "false")]).await.unwrap();
    assert_eq!(site.text("out").await, "toggled false");

    let url = format!("{}/pointer", site.url);
    site.page.navigate(&url).await.unwrap();
    let acted = site.click("#dark").await.unwrap();
    let via = acted.via.unwrap();
    assert!(
        via.starts_with("switch \"Dark mode switch\" [ref="),
        "{via}"
    );
    assert_eq!(site.text("mode").await, "Dark.");
}

#[tokio::test]
async fn a_disabled_button_is_waited_for_and_told_when_it_stays() {
    let site = open!("ready");
    let mail = site.at("#mail").await;
    let e = site.click("#next").await.unwrap_err();
    assert_eq!(e.kind, Kind::Disabled);
    assert!(
        e.text.contains("its form still wants textbox \"Mail\""),
        "{e}"
    );
    let done = site.page.fill(&[field(&mail, "a@b.test")]).await.unwrap();
    assert_eq!(done.fields[0].kept, None);
    site.click("#next").await.unwrap();
    assert_eq!(site.text("out").await, "clicked next");
    let e = site.click("#passes").await.unwrap_err();
    assert_eq!(e.kind, Kind::Disabled);
    assert!(e.text.contains("pointer-events"), "{e}");
}

#[tokio::test]
async fn an_element_that_was_drawn_anew_is_found_again() {
    let site = open!("ready");
    let row = site.at("#row").await;
    // Once before the click, and all the time while it waits.
    site.js("draw(); window.timer = setInterval(draw, 200)")
        .await;
    let acted = site
        .page
        .click(&row, &ClickOptions::default())
        .await
        .unwrap();
    assert!(acted.again, "{acted}");
    assert_eq!(site.text("out").await, "clicked row");
    site.js("clearInterval(timer); document.getElementById('list').replaceChildren()")
        .await;
    let e = site.page.click(&row, &ClickOptions::default()).await;
    assert_eq!(e.unwrap_err().kind, Kind::StaleRef);
}

#[tokio::test]
async fn a_row_that_went_is_not_another_one() {
    let site = open!("odd");
    let mut rows = Vec::new();
    for n in 1..=3 {
        rows.push(site.at(&format!("#rows li:nth-child({n}) button")).await);
    }
    // Two of them go, then what is left is drawn anew.
    for after in [
        "document.querySelectorAll('#rows li').forEach((li, i) => i < 2 && li.remove())",
        "rows('three')",
    ] {
        site.js(after).await;
        let o = ClickOptions::default();
        let e = site.page.click(&rows[0], &o).await.unwrap_err();
        assert_eq!(e.kind, Kind::StaleRef, "{e}");
        assert_eq!(site.text("out").await, "-");
    }
}

#[tokio::test]
async fn toggles_that_show_only_their_label_are_used_by_it() {
    let site = open!("odd");
    for id in ["far", "small"] {
        site.click(&format!("#{id}")).await.unwrap();
        assert_eq!(site.text("out").await, format!("{id} true"));
        let r = site.at(&format!("#{id}")).await;
        site.page.fill(&[field(&r, "false")]).await.unwrap();
        assert_eq!(site.text("out").await, format!("{id} false"));
    }
    let e = site.click("#alone").await.unwrap_err();
    assert_eq!(e.kind, Kind::Hidden, "{e}");
    let args = call(&e, "browser_press");
    assert!(args.contains(r#""key":"Space""#), "{e}");
    let r = ref_in(args);
    site.page.press(Some(&r), "Space").await.unwrap();
    assert_eq!(site.text("out").await, "alone true");

    // One that the page draws anew, and a button that has no box of its own.
    let r = site.at("#anew").await;
    let done = site.page.fill(&[field(&r, "true")]).await.unwrap();
    assert_eq!(done.fields[0].kept, None);
    site.click("#flat").await.unwrap();
    assert_eq!(site.text("out").await, "clicked flat");
}

#[tokio::test]
async fn an_element_taller_than_the_view_is_scrolled_through() {
    let site = open!("odd");
    let down = Scroll {
        r: Some(site.at("#tall").await),
        direction: Some(Direction::Down),
        pixels: Some(500),
        ..Scroll::default()
    };
    let mut last = -1.0;
    for _ in 0..4 {
        site.page.scroll(&down).await.unwrap();
        let now = site.js("scrollY").await.as_f64().unwrap();
        assert!(now > last + 300.0, "{now} after {last}");
        last = now;
    }
}

#[tokio::test]
async fn a_control_in_a_shadow_root_is_clicked_on_what_it_shows() {
    let site = open!("parts");
    for (name, says) in [
        ("Slotted words", "clicked my-button"),
        ("Shut words", "clicked shut-button"),
    ] {
        let r = site.page.probe_named("button", name).await.unwrap();
        let o = ClickOptions::default();
        site.page.click(&r, &o).await.unwrap();
        assert_eq!(site.text("out").await, says);
    }
    let url = format!("{}/shadow", site.url);
    site.page.navigate(&url).await.unwrap();
    let r = site.page.probe_named("button", "Inside").await.unwrap();
    let o = ClickOptions::default();
    site.page.click(&r, &o).await.unwrap();
    assert_eq!(site.text("out").await, "Clicked inside.");
}

#[tokio::test]
async fn a_frame_of_another_site_is_acted_in_where_it_is_in_view() {
    let site = open!("parts");
    let r = site.at("iframe >>> #inner").await;
    site.page.click(&r, &ClickOptions::default()).await.unwrap();
    assert_eq!(site.out("-").await, "clicked inner");
    let r = site.at("iframe >>> #field").await;
    let typed = site.page.type_text(&r, "hello", true, false).await.unwrap();
    assert_eq!(typed.kept, None);
    assert_eq!(site.out("clicked inner").await, "typed hello");

    let url = format!("{}/frame/covered", site.url);
    site.page.navigate(&url).await.unwrap();
    let send = site.at("iframe >>> button").await;
    let o = ClickOptions::default();
    let e = site.page.click(&send, &o).await.unwrap_err();
    assert_eq!(e.kind, Kind::Covered);
    assert!(e.text.contains("covered by dialog \"Notice\""), "{e}");
    site.click("#hide").await.unwrap();
    site.page.click(&send, &o).await.unwrap();
}

#[tokio::test]
async fn a_click_has_a_point_a_button_and_keys() {
    let site = open!("keys");
    let button = site.at("#click").await;
    for (o, want) in [
        (ClickOptions::default(), "Clicked click left"),
        (
            ClickOptions {
                double: true,
                modifiers: vec![Modifier::Control],
                ..ClickOptions::default()
            },
            "Clicked dblclick left Control",
        ),
        (
            ClickOptions {
                button: Button::Middle,
                modifiers: vec![Modifier::Shift],
                ..ClickOptions::default()
            },
            "Clicked auxclick middle Shift",
        ),
    ] {
        site.page.click(&button, &o).await.unwrap();
        assert_eq!(site.text("out").await, want);
    }
    let input = site.at("#field").await;
    let pressed = site.page.press(Some(&input), "a").await.unwrap();
    assert_eq!(pressed.what, "a in textbox \"Type here\"");
    for (chord, want) in [
        ("Shift+b", "Pressed Shift+B"),
        ("Control+Shift+K", "Pressed Control+Shift+K"),
        ("ArrowLeft", "Pressed ArrowLeft"),
    ] {
        site.page.press(None, chord).await.unwrap();
        assert_eq!(site.text("out").await, want);
    }
    assert_eq!(site.js("field.value").await, "aB");
    site.page.press(Some(&input), "Control+a").await.unwrap();
    site.page.press(None, "Backspace").await.unwrap();
    assert_eq!(site.js("field.value").await, "");

    let url = format!("{}/pointer", site.url);
    site.page.navigate(&url).await.unwrap();
    let board = site.at("#board").await;
    let at = |x, y| ClickOptions {
        at: Some(Point { x, y }),
        ..ClickOptions::default()
    };
    site.page.click(&board, &at(230.0, 150.0)).await.unwrap();
    assert_eq!(site.text("hit").await, "Hit red at 230,150. Zoom 1.00");
    let e = site.page.click(&board, &at(400.0, 10.0)).await.unwrap_err();
    assert_eq!(e.kind, Kind::Argument);
}

fn drag(from: &str) -> Drag {
    Drag {
        from: from.into(),
        ..Drag::default()
    }
}

#[tokio::test]
async fn html_drag_and_drop_is_taken() {
    let site = open!("drag");
    let o = Drag {
        to: Some(site.at("#done").await),
        ..drag(&site.at("#card").await)
    };
    let done = site.page.drag(&o).await.unwrap();
    assert_eq!(
        (done.took, done.how.as_str()),
        (Some(true), "the page took the drop")
    );
    assert_eq!(site.text("out").await, "Card dropped on Done.");

    // The target is far below the view.
    let url = format!("{}/drags", site.url);
    site.page.navigate(&url).await.unwrap();
    let o = Drag {
        to: Some(site.at("#bin").await),
        ..drag(&site.at("#card").await)
    };
    let done = site.page.drag(&o).await.unwrap();
    assert_eq!(done.took, Some(true));
    assert_eq!(site.text("out").await, "dropped card");
    assert_eq!(site.js("down").await, false);
}

#[tokio::test]
async fn a_list_that_follows_the_pointer_is_sorted() {
    let site = open!("pointer");
    let o = Drag {
        to: Some(site.at("#order li:nth-child(3)").await),
        ..drag(&site.at("#order li:nth-child(1)").await)
    };
    let done = site.page.drag(&o).await.unwrap();
    assert_eq!(done.took, Some(true), "{done:?}");
    assert_eq!(site.text("sorted").await, "Sorted: Beta, Gamma, Alpha.");
    let o = Drag {
        by: Some(Point { x: 0.0, y: -90.0 }),
        ..drag(&site.at("#order li:nth-child(3)").await)
    };
    site.page.drag(&o).await.unwrap();
    assert_eq!(site.text("sorted").await, "Sorted: Alpha, Beta, Gamma.");
}

#[tokio::test]
async fn sliders_are_dragged_by_their_knob() {
    let site = open!("drags");
    let by = |x| Some(Point { x, y: 0.0 });
    let o = Drag {
        by: by(142.0),
        ..drag(&site.at("#volume").await)
    };
    let done = site.page.drag(&o).await.unwrap();
    assert_eq!(done.how, "its value is now 70");
    let o = Drag {
        by: by(140.0),
        ..drag(&site.at("#knob").await)
    };
    let done = site.page.drag(&o).await.unwrap();
    assert_eq!(
        (done.took, done.how.as_str()),
        (Some(true), "its value is now 50")
    );
    let o = Drag {
        by: by(100.0),
        ..drag(&site.at("#still").await)
    };
    let done = site.page.drag(&o).await.unwrap();
    assert_eq!(done.took, Some(false), "{done:?}");
    // A clock that ticks says nothing about the drag.
    site.js("setInterval(() => ($('out').textContent = performance.now()), 20)")
        .await;
    let done = site.page.drag(&o).await.unwrap();
    assert_eq!(done.took, None, "{done:?}");
}

#[tokio::test]
async fn an_action_that_is_dropped_lets_go() {
    let site = open!("drags");
    let o = Drag {
        by: Some(Point { x: 100.0, y: 0.0 }),
        pause: Duration::from_secs(2),
        ..drag(&site.at("#knob").await)
    };
    let dragging = tokio::time::timeout(Duration::from_millis(700), site.page.drag(&o));
    assert!(dragging.await.is_err());
    // The next action waits until the button is up.
    site.page.press(None, "Escape").await.unwrap();
    assert_eq!(site.js("down").await, false);
    // And so with keys that are down while the page hangs.
    site.js("addEventListener('keydown', (e) => { if (e.key === 'K') { const t = Date.now() + 400; while (Date.now() < t); } })")
        .await;
    let pressing = site.page.press(None, "Control+Shift+k");
    let pressing = tokio::time::timeout(Duration::from_millis(200), pressing);
    assert!(pressing.await.is_err());
    site.page.press(None, "Escape").await.unwrap();
    assert_eq!(site.js("keys").await, 0);
}

#[tokio::test]
async fn a_dialog_is_the_effect_of_a_click_and_the_button_goes_up_behind_it() {
    let site = open!("links");
    let began = Instant::now();
    let acted: Acted = site.click("#asks").await.unwrap();
    assert!(began.elapsed() < Duration::from_secs(2) && !acted.navigated);
    let dialog = site.page.dialog().unwrap();
    assert_eq!(dialog.kind, "confirm");
    let waited = site
        .page
        .wait(&WaitFor::Address("/never".into()), Duration::from_secs(5))
        .await
        .unwrap();
    assert!(!waited.met && waited.waited < Duration::from_secs(1));
    assert!(waited.instead.unwrap().contains("confirm \"Sure?\""));
    site.page.answer_dialog(true, None).await.unwrap();
    // The next action comes behind the release.
    site.page.press(None, "Escape").await.unwrap();
    assert_eq!(site.text("out").await, "true up");
}

#[tokio::test]
async fn the_page_and_its_boxes_scroll() {
    let site = open!("drag");
    let down = |r: Option<String>, pixels| Scroll {
        r,
        direction: Some(Direction::Down),
        pixels,
        ..Scroll::default()
    };
    let log = site.at("#log").await;
    let done = site.page.scroll(&down(Some(log), Some(200))).await.unwrap();
    assert!(
        done.how.starts_with("a scrolling box is at 200 of "),
        "{done:?}"
    );
    let url = format!("{}/ready", site.url);
    site.page.navigate(&url).await.unwrap();
    site.js("scrollTo(0, 500)").await;
    // A page that swallows the wheel is scrolled all the same.
    site.js("addEventListener('wheel', (e) => e.preventDefault(), { passive: false })")
        .await;
    let done = site.page.scroll(&down(None, Some(300))).await.unwrap();
    assert!(done.how.starts_with("the page is at 800 of "), "{done:?}");
    let low = Scroll {
        r: Some(site.at("#low").await),
        ..Scroll::default()
    };
    site.page.scroll(&low).await.unwrap();
    let seen =
        "low.getBoundingClientRect().bottom <= innerHeight && low.getBoundingClientRect().top >= 0";
    assert_eq!(site.js(seen).await, true);

    let url = format!("{}/pointer", site.url);
    site.page.navigate(&url).await.unwrap();
    let turn = Scroll {
        r: Some(site.at("#board").await),
        wheel: Some(Wheel {
            at: Some(Point { x: 50.0, y: 50.0 }),
            dy: -120.0,
            modifiers: vec![Modifier::Control],
            ..Wheel::default()
        }),
        ..Scroll::default()
    };
    assert_eq!(
        site.page.scroll(&turn).await.unwrap().how,
        "the page took it"
    );
    assert_eq!(site.text("hit").await, "Zoomed. Zoom 1.25");
}
