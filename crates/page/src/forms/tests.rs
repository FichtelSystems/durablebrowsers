use serde_json::{Value, json};

use crate::act::tests::{button, field, goes_at, leaves_at, mouse, own, state};
use crate::{ClickOptions, Field, Kind};

const CHOSEN: &str = "globalThis.picked || []";

fn kind(kind: &str, on: bool) -> Value {
    json!({"value": {"kind": kind, "type": "date", "on": on, "radio": false, "typed": false}})
}

fn give(r: &str, value: &str) -> Field {
    Field {
        r: r.into(),
        value: value.into(),
    }
}

#[tokio::test]
async fn a_choice_that_loads_another_page_is_done() {
    let (site, script) = button(&[state("ok")]).await;
    let page = &site.page;
    field(&script, "", false, 0);
    script.says("const role =", kind("select", false));
    let label = format!("Germany, {}hunter2-secret", "x".repeat(45));
    page.book().hold("hunter2-secret");
    script.says("const select =", json!({"value": {"chosen": [label]}}));
    leaves_at(&site, &script, CHOSEN);
    let chosen = page.select("e1", &["de".into()]).await.unwrap();
    assert!(chosen.acted.navigated);
    let label = &chosen.chosen[0];
    assert!(
        label.starts_with("Germany") && !label.contains("hun"),
        "{label}"
    );

    // It takes the refs with it, so the others are left.
    let (site, script) = button(&[state("ok")]).await;
    let page = &site.page;
    script.says("const role =", kind("select", false));
    script.says("const select =", json!({"value": {"chosen": ["Germany"]}}));
    page.number(&page.root(), 11, "combobox \"Country\"");
    page.number(&page.root(), 21, "textbox \"Town\"");
    leaves_at(&site, &script, CHOSEN);
    page.take_notices();
    let filled = page.fill(&[give("e1", "de"), give("e2", "Hof")]).await;
    let filled = filled.unwrap();
    assert_eq!(filled.fields.len(), 1);
    assert!(filled.fields[0].acted.navigated);
    assert_eq!(filled.left, ["textbox \"Town\""]);
    let lines = page.take_notices();
    assert!(
        lines[0].contains(r#"with combobox "Country""#) && lines[0].contains(r#"textbox "Town""#),
        "{lines:?}"
    );
}

#[tokio::test]
async fn a_page_that_comes_after_a_field_is_not_the_next_ones_failure() {
    let (site, script) = button(&[state("ok")]).await;
    let page = &site.page;
    page.number(&page.root(), 21, "textbox \"Town\"");
    field(&script, "x", false, 0);
    script.says("const role =", kind("text", false));
    let (fake, answers) = (site.fake.clone(), script.clone());
    site.fake.on("Runtime.callFunctionOn", move |call| {
        // As the second field is looked for.
        if own(call).contains("(need, at, many)") && !fake.calls_of("Input.insertText").is_empty() {
            crate::testing::navigated(&fake, "L1", "https://site.example/next");
            return cdp::fake::Reply::Error("Cannot find context with specified id");
        }
        answers.answer(call)
    });
    let filled = page.fill(&[give("e1", "x"), give("e2", "Hof")]).await;
    let filled = filled.unwrap();
    assert!(filled.fields.len() == 1 && filled.fields[0].acted.navigated);
    assert_eq!(filled.left, ["textbox \"Town\""]);
}

#[tokio::test]
async fn a_toggle_that_is_drawn_anew_is_read_where_it_is_now() {
    let (site, script) = button(&[state("ok")]).await;
    let page = &site.page;
    field(&script, "", false, 0);
    script.says("const role =", kind("toggle", false));
    let node = |id: i64| json!({"backendDOMNodeId": id, "role": {"value": "button"}, "name": {"value": "Go"}});
    site.fake.on(
        "Accessibility.queryAXTree",
        move |_| json!({"nodes": [node(12)]}),
    );
    site.fake.on("DOM.resolveNode", |call| {
        let new = call.params["backendNodeId"] == 12;
        json!({"object": {"objectId": if new { "NEW" } else { "O" }}})
    });
    let (fake, answers) = (site.fake.clone(), script.clone());
    site.fake.on("Runtime.callFunctionOn", move |call| {
        let clicked = !fake.calls_of("Input.dispatchMouseEvent").is_empty();
        if clicked && own(call).contains("const role =") {
            let new = call.params["objectId"] == "NEW";
            return json!({"result": {"value": {
                "kind": "toggle", "type": "", "gone": !new, "on": new, "radio": false, "typed": false,
            }}})
            .into();
        }
        answers.answer(call)
    });
    let filled = page.fill(&[give("e1", "true")]).await.unwrap();
    assert_eq!(filled.fields[0].kept, None);
    assert_eq!(page.element("e1").unwrap().node, 12);

    // One that nothing takes the place of was clicked all the same.
    let (site, script) = button(&[state("ok")]).await;
    field(&script, "", false, 0);
    script.says("const role =", kind("toggle", false));
    let (site, script) = (std::sync::Arc::new(site), script);
    let (at, page, fake) = (site.clone(), site.page.clone(), site.fake.clone());
    fake.on("Input.dispatchMouseEvent", move |_| {
        goes_at(&at, &script, "const role =");
        json!({})
    });
    let filled = page.fill(&[give("e1", "true")]).await.unwrap();
    let kept = filled.fields[0].kept.as_deref().unwrap();
    assert!(kept.contains("take a new snapshot"), "{kept}");
}

#[tokio::test]
async fn an_option_that_is_clicked_may_load_another_page() {
    let (site, script) = button(&[state("option")]).await;
    script.says("const select =", json!({"value": {"chosen": ["Go"]}}));
    leaves_at(&site, &script, CHOSEN);
    let acted = site.page.click("e1", &ClickOptions::default()).await;
    assert!(acted.unwrap().navigated);
}

#[tokio::test]
async fn fill_stops_at_the_first_that_fails_and_says_which_were_filled() {
    let (site, script) = button(&[state("ok")]).await;
    let page = &site.page;
    page.number(&page.root(), 21, "textbox \"Name\"");
    field(&script, "Dana", false, 0);
    script.says("const role =", kind("text", false));
    let done = page.fill(&[give("e2", "Dana")]).await.unwrap();
    assert_eq!((done.fields.len(), done.masked), (1, 0));
    let e = page.fill(&[give("e2", "Dana"), give("e9", "x")]).await;
    let e = e.unwrap_err();
    assert_eq!(e.kind, Kind::StaleRef);
    assert!(e.text.contains("(filled before it: "), "{e}");

    script.says("const role =", kind("toggle", true));
    page.fill(&[give("e1", "true")]).await.unwrap();
    assert!(mouse(&site).is_empty(), "it was on already");
    let e = page.fill(&[give("e1", "maybe")]).await.unwrap_err();
    assert!(e.text.contains(r#""true" or "false""#), "{e}");
    let e = page.fill(&[give("e1", "false")]).await.unwrap_err();
    assert_eq!(e.kind, Kind::Disabled, "it stayed on: {e}");
    assert_eq!(mouse(&site).len(), 3);

    script.says("const role =", kind("file", false));
    let e = page.fill(&[give("e1", "x")]).await.unwrap_err();
    assert!(e.text.contains("browser_upload"), "{e}");
    let e = page.fill(&vec![give("e1", "x"); 51]).await.unwrap_err();
    assert!(e.text.contains("at most 50"), "{e}");
}

#[tokio::test]
async fn options_are_chosen_by_value_or_label() {
    let (site, script) = button(&[state("ok")]).await;
    field(&script, "", false, 0);
    script.says("const role =", kind("select", false));
    let select = |values: &'static [&'static str]| {
        let page = site.page.clone();
        let values: Vec<String> = values.iter().map(|v| v.to_string()).collect();
        async move { page.select("e1", &values).await }
    };
    let chosen = json!({"value": {"chosen": ["Germany"]}});
    script.says("const select =", chosen);
    script.says(CHOSEN, json!({"value": true}));
    assert_eq!(select(&["de"]).await.unwrap().chosen, ["Germany"]);
    script.says(CHOSEN, json!({"value": false}));
    let e = select(&["de"]).await.unwrap_err();
    assert!(e.text.contains("did not keep the choice"), "{e}");
    let none =
        json!({"value": {"wrong": "no option", "want": "xx", "have": ["Germany", "France"]}});
    script.says("const select =", none);
    let e = select(&["xx"]).await.unwrap_err();
    assert_eq!(e.kind, Kind::NotFound);
    assert!(
        e.text
            .ends_with(r#"has no option "xx"; it has "Germany", "France""#),
        "{e}"
    );
    script.says("const role =", kind("other", false));
    let e = select(&["de"]).await.unwrap_err();
    assert!(e.text.contains("is not a select"), "{e}");
    assert_eq!(select(&[]).await.unwrap_err().kind, Kind::Argument);
}
