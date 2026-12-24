//! Choosing options, and filling a form: each field as its kind takes a value.

mod choose;

use std::time::Duration;

use serde::Deserialize;
use tokio::time::Instant;

use crate::act::{Act, Acted, Equal, Need, Spot, script};
use crate::error::fail;
use crate::pointer::{Before, ClickOptions};
use crate::typing::UNREAD;
use crate::world::Arg;
use crate::{Kind, Page, Result, clean};

const KIND: &str = script!("kind.js");
const SET: &str = script!("set_value.js");

/// The most fields of a fill, options of a select and files of an upload that one call takes.
pub const MAX_ITEMS: usize = 50;
/// The most time one call has for all its fields.
const WHOLE: Duration = Duration::from_secs(20);
/// How long a checkbox may take to change.
const TURNS: Duration = Duration::from_millis(if cfg!(test) { 60 } else { 1000 });
const PAUSE: Duration = Duration::from_millis(if cfg!(test) { 5 } else { 50 });
/// The most fields that a line names.
const NAMED: usize = 4;

#[derive(Clone, Debug, PartialEq)]
pub struct Field {
    pub r: String,
    pub value: String,
}

#[derive(Clone, Debug, Default, PartialEq)]
pub struct Filled {
    pub fields: Vec<FilledField>,
    /// How many of them took a password, which is masked from now on.
    pub masked: usize,
    /// The fields that are not filled, because one before them loaded another page. A notice says so too.
    pub left: Vec<String>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct FilledField {
    pub acted: Acted,
    /// What became of the value, when it is not in the field as it was given.
    pub kept: Option<String>,
}

#[derive(Clone, Debug, PartialEq)]
pub struct Selected {
    pub acted: Acted,
    /// The labels of the options that are chosen now.
    pub chosen: Vec<String>,
}

#[derive(Deserialize)]
struct FieldKind {
    kind: String,
    r#type: String,
    /// It is in no document any more.
    #[serde(default)]
    gone: bool,
    on: bool,
    radio: bool,
    /// A combobox that takes text.
    typed: bool,
}

/// What a field made of its value.
#[derive(Default)]
struct Took {
    kept: Option<String>,
    /// The field was gone once it had the value.
    unread: bool,
}

impl Took {
    fn unread() -> Took {
        Took {
            kept: None,
            unread: true,
        }
    }
}

/// How a value of an input is written that takes no typing; `None` for any other type.
pub(crate) fn written_as(kind: &str) -> Option<&'static str> {
    Some(match kind {
        "date" => "yyyy-mm-dd",
        "time" => "hh:mm",
        "datetime-local" => "yyyy-mm-ddThh:mm",
        "month" => "yyyy-mm",
        "week" => "yyyy-Www",
        "color" => "#rrggbb",
        "range" => "a number in its range",
        _ => return None,
    })
}

impl Page {
    /// Chooses options of a select by value or label; of a list that a page draws itself, one.
    pub async fn select(&self, r: &str, values: &[String]) -> Result<Selected> {
        if values.is_empty() {
            fail!(
                Argument,
                "values is empty: name the options to choose, by value or label"
            );
        }
        if values.len() > MAX_ITEMS {
            fail!(
                Argument,
                "values has {} options: at most {MAX_ITEMS} go in one call",
                values.len()
            );
        }
        let mut act = Act::begin(self, "browser_select").await?;
        let r = act.field(r, false).await?.unwrap_or_else(|| r.to_string());
        let spot = act.ready(&r, Need::CONTROL, None).await?;
        act.placed(&r, &spot)?;
        let kind = act.kind(&spot).await?;
        let before = Before::of(self);
        let chosen = match (kind.kind.as_str(), values) {
            ("select", _) => act.choose(&r, &spot, values).await?.0,
            ("combo", [one]) => {
                act.renew();
                match act.pick(&r, &spot, one, kind.typed).await? {
                    (Some(chosen), _) => vec![chosen],
                    (None, false) => vec![one.clone()],
                    (None, true) => fail!(
                        StaleRef,
                        "{r} ({}): the page changed before an option was chosen, take a new snapshot",
                        spot.element.what
                    ),
                }
            }
            _ => fail!(
                Argument,
                "{r} ({}) is not a select: click it, then click its option, browser_click {{\"ref\":\"{r}\"}}",
                spot.element.what
            ),
        };
        let mut acted = spot.acted();
        acted.navigated = before.settled(self, "").await;
        Ok(Selected { acted, chosen })
    }

    /// Fills fields one after the other. It stops at the first that fails, whose error names those that were
    /// filled, and behind one that loads another page, which the fields that are left are not on.
    pub async fn fill(&self, fields: &[Field]) -> Result<Filled> {
        if fields.is_empty() {
            fail!(Argument, "fields is empty: give each field's ref and value");
        }
        if fields.len() > MAX_ITEMS {
            fail!(
                Argument,
                "fields has {} fields: at most {MAX_ITEMS} go in one call",
                fields.len()
            );
        }
        let mut act = Act::begin(self, "browser_fill").await?;
        // Now: another page takes the refs with it.
        let name = |f: &Field| self.names(&f.r).unwrap_or_else(|| clean(&f.r, 20));
        let names: Vec<String> = fields.iter().map(name).collect();
        let whole = Instant::now() + WHOLE;
        let mut before = Before::of(self);
        let mut filled = Filled::default();
        for (at, field) in fields.iter().enumerate() {
            act.renew();
            act.end = act.end.min(whole);
            match act.fill(field, &mut filled.masked).await {
                Ok((mut done, unread)) => {
                    let last = at + 1 == fields.len();
                    if last || unread || before.begun(self) {
                        done.acted.navigated = before.settled(self, "").await;
                        before = Before::of(self);
                    }
                    let loads = done.acted.navigated;
                    if unread && !loads && done.kept.is_none() {
                        done.kept = Some(UNREAD.into());
                    }
                    filled.fields.push(done);
                    if loads && !last {
                        self.leave(&mut filled, &names[at + 1..]);
                        break;
                    }
                }
                Err(mut e) => {
                    // The page that the field before it loads may show only now.
                    let lost = matches!(
                        e.kind,
                        Kind::StaleRef | Kind::Browser | Kind::TimedOut | Kind::Dialog
                    );
                    if lost && at > 0 && before.settled(self, "").await {
                        self.leave(&mut filled, &names[at..]);
                        break;
                    }
                    let done: Vec<&str> = filled
                        .fields
                        .iter()
                        .map(|f| f.acted.what.as_str())
                        .collect();
                    if !done.is_empty() {
                        // Before the lines of the page, which end an error.
                        let line = e.text.find('\n').unwrap_or(e.text.len());
                        let said = format!(" (filled before it: {})", done.join(", "));
                        e.text.insert_str(line, &said);
                    }
                    return Err(e);
                }
            }
        }
        Ok(filled)
    }

    /// Another page came with the last field that was filled.
    fn leave(&self, filled: &mut Filled, left: &[String]) {
        let Some(last) = filled.fields.last_mut() else {
            return;
        };
        last.acted.navigated = true;
        let mut names: Vec<String> = left.iter().take(NAMED).map(|n| clean(n, 30)).collect();
        if left.len() > NAMED {
            names.push(format!("{} more", left.len() - NAMED));
        }
        self.notice(&format!(
            "the page changed with {}, so these are not filled: {}. browser_snapshot has the new page's refs",
            clean(&last.acted.what, 40),
            names.join(", ")
        ));
        filled.left = left.to_vec();
    }
}

impl Act {
    async fn kind(&self, spot: &Spot) -> Result<FieldKind> {
        self.timely(self.world.call(&spot.object, KIND, &[])).await
    }

    /// Runs a read of the page within the action's time.
    pub(crate) async fn timely<T>(&self, work: impl Future<Output = Result<T>>) -> Result<T> {
        match tokio::time::timeout_at(self.landing(), self.page.unless_dialog(work)).await {
            Ok(done) => done?,
            Err(_) => fail!(
                TimedOut,
                "the page did not answer in time: its script is busy. Wait with browser_wait, then try again"
            ),
        }
    }

    /// Fills one field, and says whether it was gone once it had its value.
    async fn fill(&mut self, field: &Field, masked: &mut usize) -> Result<(FilledField, bool)> {
        let r = match self.field(&field.r, false).await? {
            Some(r) => r,
            None => field.r.clone(),
        };
        let spot = self.ready(&r, Need::FIELD, None).await?;
        self.placed(&r, &spot)?;
        let kind = self.kind(&spot).await?;
        let what = &spot.element.what;
        let mut acted = spot.acted();
        let given = field.value.as_str();
        let took = match kind.kind.as_str() {
            "text" => {
                let taken = self.type_into(&r, &spot, given, true).await?;
                *masked += usize::from(taken.masked);
                Took {
                    kept: taken.kept,
                    unread: taken.unread,
                }
            }
            "select" => Took {
                kept: None,
                unread: self.choose(&r, &spot, &[given.to_string()]).await?.1,
            },
            "combo" => {
                let (chosen, unread) = self.pick(&r, &spot, given, kind.typed).await?;
                let kept = match chosen {
                    Some(chosen) if chosen == given => None,
                    Some(chosen) => Some(format!("chose \"{chosen}\"")),
                    None if unread => Some("the page changed before an option was chosen".into()),
                    None => Some("no list opened for it: the text stays as it was typed".into()),
                };
                Took { kept, unread }
            }
            "toggle" => {
                let Some(want) = truth(given) else {
                    fail!(Argument, "{r} ({what}) takes \"true\" or \"false\"");
                };
                let mut unread = false;
                if want != kind.on {
                    if !want && kind.radio {
                        fail!(
                            Argument,
                            "{r} ({what}) is a radio button: choose another of its group instead"
                        );
                    }
                    (acted, unread) = self.turn(&r, want).await?;
                }
                Took { kept: None, unread }
            }
            "set" => self.set(&r, &spot, &kind.r#type, given).await?,
            "file" => fail!(
                Argument,
                "{r} ({what}) is a file input: give it files with browser_upload {{\"ref\":\"{r}\"}}"
            ),
            _ => fail!(
                Argument,
                "{r} ({what}) is no field: click it, or give the ref of a textbox, checkbox or select from browser_snapshot"
            ),
        };
        let kept = took.kept;
        Ok((FilledField { acted, kept }, took.unread))
    }

    /// Clicks a checkbox and waits until it is as wanted. True says that it went with the click, and nothing
    /// equal came.
    async fn turn(&mut self, r: &str, want: bool) -> Result<(Acted, bool)> {
        let spot = self.ready(r, Need::CLICK, None).await?;
        if !self
            .click_at(spot.x, spot.y, &ClickOptions::default())
            .await?
        {
            return Ok((spot.acted(), false));
        }
        let end = Instant::now() + TURNS;
        let mut element = spot.element.clone();
        let mut on = spot.object.clone();
        loop {
            let read = self.world.call::<FieldKind>(&on, KIND, &[]);
            let Some(now) = self.read_back(read).await? else {
                return Ok((spot.acted(), true));
            };
            let late = Instant::now() > end;
            if now.gone {
                // The page drew it anew, and the one that went stays as it was.
                if late {
                    return Ok((spot.acted(), true));
                }
                let equal = async { Ok(self.equal(&element).await) };
                if let Some(Equal::One(node)) = self.read_back(equal).await? {
                    element = self.page.moved(&element, node);
                    if let Ok(new) = self.world.element(r, &element).await {
                        on = new;
                        continue;
                    }
                }
            } else if now.on == want {
                return Ok((spot.acted(), false));
            } else if late {
                fail!(
                    Disabled,
                    "{r} ({}) was clicked and stayed {}: the page may ask for something first, take a new snapshot",
                    spot.element.what,
                    if want { "off" } else { "on" }
                );
            }
            tokio::time::sleep(PAUSE).await;
        }
    }

    async fn set(&self, r: &str, spot: &Spot, kind: &str, given: &str) -> Result<Took> {
        let given = given.trim();
        let args = [Arg::from(given)];
        let took: String = self
            .timely(self.world.call(&spot.object, SET, &args))
            .await?;
        let same = |a: &str, b: &str| {
            a.eq_ignore_ascii_case(b)
                || a.parse::<f64>()
                    .is_ok_and(|a| b.parse::<f64>().is_ok_and(|b| (a - b).abs() < 1e-9))
        };
        // The browser puts its own default for what it cannot read as a colour or a number.
        let refused = match kind {
            "color" => !same(&took, given),
            "range" => given.parse::<f64>().is_err(),
            _ => took.is_empty() && !given.is_empty(),
        };
        if refused {
            fail!(
                Argument,
                "{r} ({}) did not take the value: a {kind} field takes {}",
                spot.element.what,
                written_as(kind).unwrap_or("another one")
            );
        }
        let Some(now) = self.read_back(self.holds(&spot.object, true)).await? else {
            return Ok(Took::unread());
        };
        let now = now.value;
        let kept = if now.is_empty() && !given.is_empty() {
            Some("the field is empty again: the page did not keep the value".into())
        } else if !same(&now, given) && !now.starts_with(given) {
            let shown = clean(&self.page.scrub(&now), 40);
            Some(format!("the page made \"{shown}\" of it"))
        } else {
            None
        };
        Ok(Took {
            kept,
            unread: false,
        })
    }
}

fn truth(text: &str) -> Option<bool> {
    match text.trim().to_ascii_lowercase().as_str() {
        "true" | "on" | "yes" | "checked" | "1" => Some(true),
        "false" | "off" | "no" | "unchecked" | "0" => Some(false),
        _ => None,
    }
}

#[cfg(test)]
mod tests;
