//! A stored secret, typed for an agent that never sees it.

use page::{Error, Given, Kind, SecretFill, SecretKind};
use secrets::{GivenKind, Secrets};
use serde::Deserialize;

use crate::Result;
use crate::call::{On, Said};
use crate::tool::{Tool, on_page};

pub(crate) const TOOLS: &[Tool] = &[Tool {
    name: "browser_fill_secret",
    title: "Fill a secret",
    description: "Type a secret the owner stored into a login field, by its name; a wrong name lists them. You never see it. \
        Only on its sites, and before any browser_evaluate, which ends with it.",
    schema: r#"{"type": "object", "required": ["ref", "secret"], "properties": {
        "ref": {"type": "string"},
        "secret": {"type": "string", "description": "The secret's name."},
        "code": {"type": "boolean", "description": "Its current one-time code instead."},
        {session}}}"#,
    hidden: &["wait"],
    run: on_page!(fill_secret),
    ..Tool::PLAIN
}];

#[derive(Deserialize)]
struct FillSecret {
    r#ref: String,
    secret: String,
    #[serde(default)]
    code: bool,
}

async fn fill_secret(on: &On<'_>, a: FillSecret) -> Result<Said> {
    let secrets = on.turn.host().secrets().clone();
    let page = on.page.clone();
    let note = match a.code {
        true => format!("filled the one-time code of {}", a.secret),
        false => format!("filled the secret {}", a.secret),
    };
    // It goes on when the caller hangs up: a secret that is half typed is in no form that is masked.
    let filling = tokio::spawn(async move { fill(&secrets, &page, &a).await });
    let (what, kept) = filling.await.unwrap_or_else(|_| {
        // Its words may be about the text.
        Err(Error::new(
            Kind::Browser,
            "The daemon failed, and the secret may have been typed: look with browser_snapshot.",
        ))
    })?;
    let mut note = format!("{note} into {what}");
    if let Some(kept) = kept {
        note += &format!("; {kept}");
    }
    on.acted(note, false).await
}

async fn fill(
    secrets: &Secrets,
    page: &page::Page,
    a: &FillSecret,
) -> Result<(String, Option<&'static str>)> {
    page.may_fill_secret()?;
    let kind = secrets.kind(&a.secret, a.code).map_err(said)?;
    let give = |field: page::SecretField| async move {
        let given = secrets.give(&a.secret, a.code, &field.origin).await;
        let given = given.map_err(said)?;
        Ok(Given {
            text: given.text.expose().to_string(),
            kind: kind_of(given.kind),
        })
    };
    let fill = page
        .fill_secret(&a.r#ref, &a.secret, kind_of(kind), give)
        .await?;
    secrets.used(&a.secret);
    match fill {
        SecretFill::Done { what, kept } => Ok((what, kept)),
        SecretFill::Unsure(e) => Err(e),
    }
}

fn kind_of(kind: GivenKind) -> SecretKind {
    match kind {
        GivenKind::Password => SecretKind::Password,
        GivenKind::Text => SecretKind::Text,
        GivenKind::Code => SecretKind::Code,
    }
}

fn said(e: secrets::Error) -> Error {
    use secrets::Error as E;
    let kind = match e {
        E::NoSuch(_) => Kind::NotFound,
        E::NoValue(_) | E::NoCode(_) => Kind::Argument,
        E::Store(_) | E::Key(_) => Kind::Browser,
        _ => Kind::Refused,
    };
    Error::new(kind, format!("the secret was not filled: {e}"))
}
