//! Forms on a real Chrome. Does nothing without `DURABLEBROWSERS_REAL_CHROME=1`.

mod chrome;
mod site;

use page::Kind;
use site::{Site, field, open};

#[tokio::test]
async fn a_form_is_filled_each_field_as_its_kind_takes_it() {
    let site = open!("fields");
    let mut fields = Vec::new();
    for (id, value) in [
        ("plain", "Dana"),
        ("card", "4111111111111111"),
        ("short", "1234567"),
        ("amount", "12.5"),
        ("password", "hunter2-secret"),
        ("time", "08:30"),
        ("month", "2026-12"),
        ("colour", "#ff8800"),
        ("volume", "47"),
        ("rich", "New words"),
        ("switch", "true"),
        ("radio", "on"),
        ("country", "Germany"),
        ("town", "Hof"),
        ("city", "berlin"),
        ("size", "Large"),
        ("q", "ber"),
        ("wrapper", "inside"),
    ] {
        fields.push(field(&site.at(&format!("#{id}")).await, value));
    }
    let done = site.page.fill(&fields).await.unwrap();
    let kept: Vec<Option<&str>> = done.fields.iter().map(|f| f.kept.as_deref()).collect();
    assert_eq!(kept[1], Some("the page made \"4111 1111 1111 1111\" of it"));
    assert_eq!(
        kept[2],
        Some("the field takes at most 5 characters: 7 were given")
    );
    assert_eq!(kept[8], Some("the page made \"50\" of it"));
    assert_eq!(kept[14], Some("chose \"Berlin\""));
    for at in [0, 3, 4, 5, 6, 7, 9, 10, 11, 12, 13, 15, 16, 17] {
        assert_eq!(kept[at], None, "field {at}");
    }
    assert_eq!(done.masked, 1);
    let holds = site
        .js("['plain','card','short','amount','time','month','colour','volume','country','town','city','q','wrapped'].map(id => $(id).value).join('|')")
        .await;
    assert_eq!(
        holds,
        "Dana|4111 1111 1111 1111|12345|12.5|08:30|2026-12|#ff8800|50|de|hof|Berlin|ber|inside"
    );
    assert_eq!(site.js("$('rich').textContent").await, "New words");
    assert_eq!(site.js("$('size').textContent").await, "Large");
    assert_eq!(site.js("$('radio').checked").await, true);
    assert_eq!(site.text("out").await, "picked Berlin");
}

#[tokio::test]
async fn a_field_that_does_not_take_the_value_says_so() {
    let site = open!("fields");
    let (plain, city) = (site.at("#plain").await, site.at("#city").await);
    let towns = "\"Berlin\", \"Bern\", \"Bergen\"";
    let lands = "it has \"-\", \"Germany\"";
    for (css, value, kind, says) in [
        ("#amount", "many", Kind::Argument, "takes a number"),
        ("#time", "noon", Kind::Argument, "takes hh:mm"),
        ("#stuck", "true", Kind::Disabled, "stayed off"),
        ("#country", "Mars", Kind::NotFound, lands),
        ("#city", "ber", Kind::NotFound, towns),
        ("#out", "x", Kind::Argument, "is no field"),
    ] {
        let r = site.at(css).await;
        let e = site
            .page
            .fill(&[field(&plain, "Dana"), field(&r, value)])
            .await
            .unwrap_err();
        assert_eq!(e.kind, kind, "{css}: {e}");
        assert!(e.text.contains(says), "{css}: {e}");
        assert!(
            e.text.contains("filled before it: textbox \"Plain\""),
            "{e}"
        );
    }
    // An editor that draws its own text takes it where the click puts the focus.
    let editor = site.at("#editor").await;
    site.js("$('behind').remove(); $('editor').onclick = () => $('plain').focus()")
        .await;
    site.page
        .type_text(&editor, " Doe", false, false)
        .await
        .unwrap();
    assert_eq!(site.js("$('plain').value").await, "Dana Doe");
    let picked = site.page.select(&city, &["Bern".into()]).await.unwrap();
    assert_eq!(picked.chosen, ["Bern"]);
}

#[tokio::test]
async fn a_password_stays_masked_also_when_a_key_changed_it() {
    let site = open!("fields");
    let password = site.at("#password").await;
    let typed = site
        .page
        .type_text(&password, "hunter2-secret", true, false)
        .await
        .unwrap();
    assert!(typed.masked);
    site.js("setInterval(() => (document.title = 'It is ' + $('password').value), 20)")
        .await;
    site.page.press(Some(&password), "Backspace").await.unwrap();
    assert_eq!(site.js("$('password').value").await, "hunter2-secre");
    tokio::time::sleep(std::time::Duration::from_millis(100)).await;
    assert_eq!(site.page.info().await.unwrap().1, "It is ••••");
}

#[tokio::test]
async fn a_password_pressed_into_a_frame_of_another_site_is_masked() {
    let site = open!("parts");
    let r = site.at("iframe >>> #secret").await;
    let o = page::ClickOptions::default();
    site.page.click(&r, &o).await.unwrap();
    for key in ["h", "u", "n", "t", "e", "r", "2"] {
        site.page.press(None, key).await.unwrap();
    }
    site.js("document.title = 'hunter2 on the hunt'").await;
    assert_eq!(site.page.info().await.unwrap().1, "•••• on the hunt");
}

#[tokio::test]
async fn a_field_that_leads_to_another_page_is_filled_and_the_rest_is_left() {
    let site = open!("leaves");
    let url = format!("{}/leaves", site.url);
    for (id, value) in [
        ("code", "123456"),
        ("country", "Germany"),
        ("agree", "true"),
        ("day", "2026-12-24"),
    ] {
        site.page.navigate(&url).await.unwrap();
        let (r, name) = (site.at(&format!("#{id}")).await, site.at("#name").await);
        let fields = [field(&r, value), field(&name, "Dana")];
        let done = site.page.fill(&fields).await;
        let done = done.unwrap_or_else(|e| panic!("{id}: {e}"));
        assert_eq!(done.fields.len(), 1, "{id}");
        assert!(done.fields[0].acted.navigated, "{id}: {done:?}");
        assert_eq!(done.left, ["textbox \"Name\""], "{id}");
        assert_eq!(site.page.info().await.unwrap().1, "Links");
    }
    site.page.navigate(&url).await.unwrap();
    let code = site.at("#code").await;
    let typed = site.page.type_text(&code, "123456", true, true).await;
    assert!(typed.unwrap().acted.navigated);
    site.page.navigate(&url).await.unwrap();
    let country = site.at("#country").await;
    let chosen = site.page.select(&country, &["de".into()]).await.unwrap();
    assert!(chosen.acted.navigated && chosen.chosen == ["Germany"]);
}

#[tokio::test]
async fn a_form_of_the_site_is_sent() {
    let site = open!("form");
    let mut fields = Vec::new();
    for (name, value) in [
        ("name", "Dana"),
        ("email", "dana@example.test"),
        ("message", "Two,\nplease."),
        ("subscribe", "true"),
        ("country", "Italy"),
        ("arrival", "2026-12-24"),
    ] {
        fields.push(field(&site.at(&format!("[name={name}]")).await, value));
    }
    site.page.fill(&fields).await.unwrap();
    let colours = site.at("[name=colours]").await;
    let chosen = site
        .page
        .select(&colours, &["red".into(), "Blue".into()])
        .await
        .unwrap();
    assert_eq!(chosen.chosen, ["Red", "Blue"]);
    site.click("#send").await.unwrap();
    assert_eq!(
        site.text("out").await,
        "Sent: name=Dana; email=dana@example.test; message=Two,\nplease.; subscribe=on; country=it; colours=red,blue; arrival=2026-12-24"
    );
    // An option has no place for the pointer; a click on it chooses it.
    let acted = site.click("option[value=fr]").await.unwrap();
    assert_eq!(acted.what, "option \"France\"");
    assert_eq!(
        site.js("document.querySelector('[name=country]').value")
            .await,
        "fr"
    );
}
