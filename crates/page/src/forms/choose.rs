//! The options of a select, and those of a list that a page draws itself.

use std::time::Duration;

use serde::Deserialize;
use tokio::time::Instant;

use super::PAUSE;
use crate::act::{Act, Need, Spot, script, value};
use crate::error::fail;
use crate::pointer::ClickOptions;
use crate::world::Arg;
use crate::{Page, Result, clean};

const CHOOSE: &str = script!("choose.js");
const CHOSEN: &str = script!("chosen.js");
const OPTIONS: &str = script!("options.js");

/// How long options may take to come: a list is often fetched, or made anew when another field changed.
const COMES: Duration = Duration::from_millis(if cfg!(test) { 60 } else { 2000 });
/// After this long the option that only resembles the text is taken.
const LOOSE: Duration = Duration::from_millis(if cfg!(test) { 20 } else { 600 });
/// The longest label in an answer.
const LABEL: usize = 60;

#[derive(Deserialize)]
struct Chosen {
    #[serde(default)]
    wrong: String,
    #[serde(default)]
    want: String,
    #[serde(default)]
    have: Vec<String>,
    #[serde(default)]
    chosen: Vec<String>,
}

impl Page {
    /// An option's label for an answer: masked before it is cut.
    fn label(&self, text: &str) -> String {
        clean(&self.scrub(text), LABEL)
    }

    fn labels(&self, list: &[String]) -> String {
        if list.is_empty() {
            return "none".into();
        }
        let list: Vec<String> = list
            .iter()
            .map(|l| format!("{:?}", self.label(l)))
            .collect();
        list.join(", ")
    }
}

impl Act {
    /// Chooses options of a select, once they are there. True says that the select was gone afterwards.
    pub(super) async fn choose(
        &self,
        r: &str,
        spot: &Spot,
        values: &[String],
    ) -> Result<(Vec<String>, bool)> {
        let what = format!("{r} ({})", spot.element.what);
        let end = (Instant::now() + COMES).min(self.landing());
        let done = loop {
            let args = [value(&values)];
            let done: Chosen = self
                .timely(self.world.call(&spot.object, CHOOSE, &args))
                .await?;
            match done.wrong.as_str() {
                "" => break done,
                // Another field's change may still be filling it.
                "no option" if Instant::now() < end => tokio::time::sleep(PAUSE).await,
                "no option" => fail!(
                    NotFound,
                    "{what} has no option {:?}; it has {}",
                    self.page.label(&done.want),
                    self.page.labels(&done.have)
                ),
                "disabled" => fail!(
                    Disabled,
                    "option {:?} of {what} is disabled",
                    self.page.label(&done.want)
                ),
                "single" => fail!(Argument, "{what} takes one option only"),
                _ => fail!(Argument, "{what} is not a select"),
            }
        };
        let kept = self.kept_choice(spot).await?;
        if kept == Some(false) {
            fail!(
                Disabled,
                "{what} went back to what it was: the page did not keep the choice, take a new snapshot"
            );
        }
        let chosen = done.chosen.iter().map(|l| self.page.label(l)).collect();
        Ok((chosen, kept.is_none()))
    }

    /// Whether the page let the choice stand; `None` when the choice took the select away.
    async fn kept_choice(&self, spot: &Spot) -> Result<Option<bool>> {
        self.read_back(self.world.call(&spot.object, CHOSEN, &[]))
            .await
    }

    /// Chooses the option of a select that was clicked: a closed select shows none to click.
    pub(crate) async fn take_option(&self, spot: &Spot) -> Result<()> {
        let args = [value(&None::<()>)];
        let done: Chosen = self
            .timely(self.world.call(&spot.object, CHOOSE, &args))
            .await?;
        if !done.wrong.is_empty() || self.kept_choice(spot).await? == Some(false) {
            fail!(
                Disabled,
                "{} could not be chosen: take a new snapshot",
                spot.element.what
            );
        }
        Ok(())
    }

    /// Picks an option of a list that the page draws: types the text when it takes one, else opens the list.
    /// `None` when no list came and the text stays as it was typed; true when the list was gone with the page.
    pub(super) async fn pick(
        &mut self,
        r: &str,
        spot: &Spot,
        given: &str,
        typed: bool,
    ) -> Result<(Option<String>, bool)> {
        let what = format!("{r} ({})", spot.element.what);
        if typed {
            let taken = self.type_into(r, spot, given, true).await?;
            if taken.stopped || taken.unread {
                return Ok((None, true));
            }
        } else {
            let at = self.ready(r, Need::CLICK, None).await?;
            if !self.click_at(at.x, at.y, &ClickOptions::default()).await? {
                return Ok((None, true));
            }
        }
        let began = Instant::now();
        // A part of a name would tell a stored secret that an option shows letter by letter.
        let whole = self.page.secret_filled();
        let option = loop {
            let args = [given.into(), Arg::from(!whole && began.elapsed() > LOOSE)];
            let find = self.world.call_object(&spot.object, OPTIONS, &args);
            match self.read_back(find).await? {
                None => return Ok((None, true)),
                Some(Some(option)) => break option,
                Some(None) => {}
            }
            if began.elapsed() > COMES {
                let args = [value(&None::<()>), Arg::from(false)];
                let shown: Vec<String> = self
                    .timely(self.world.call(&spot.object, OPTIONS, &args))
                    .await?;
                if !shown.is_empty() {
                    fail!(
                        NotFound,
                        "{what} has no option like that; its list shows {}",
                        self.page.labels(&shown)
                    );
                }
                if typed {
                    return Ok((None, false));
                }
                fail!(
                    NotFound,
                    "{what} was clicked and showed no list of options: take a new snapshot to see what opened"
                );
            }
            tokio::time::sleep(PAUSE).await;
        };
        let name = self.ref_of("", &spot.element, &option).await;
        self.renew();
        let option = self.ready(&name, Need::CLICK, None).await?;
        self.click_at(option.x, option.y, &ClickOptions::default())
            .await?;
        let what = option.element.what;
        let label = what
            .split_once(" \"")
            .and_then(|(_, n)| n.strip_suffix('"'));
        let label = label.map_or_else(|| given.to_string(), |l| clean(l, LABEL));
        Ok((Some(label), false))
    }
}
