//! Elements by text and role, without a snapshot.

use std::collections::HashMap;
use std::fmt::Write;

use crate::error::fail;
use crate::snapshot::Mode;
use crate::snapshot::outline::{Item, Outline, quote};
use crate::snapshot::rows::Row;
use crate::{Page, Result, clean};

const LIMIT: usize = 10;
/// How many are named when nothing fits.
const NEAREST: usize = 5;
/// How alike two texts are, from 0 to 1, for one to be named in the other's place.
const ALIKE: f32 = 0.35;
/// Bounds what a line says of where its element is.
const PLACE: usize = 40;
/// Bounds the text inside an element that is looked at.
const INSIDE: usize = 500;

/// Which elements to look for: by text, by role or by both.
#[derive(Clone, Debug, Default)]
pub struct FindOptions {
    /// A part of the name, the value or the text inside, in any case.
    pub text: String,
    /// The role as a snapshot writes it: link, button, textbox.
    pub role: String,
    /// How many to answer with; 0 for the default of 10.
    pub limit: usize,
}

/// The elements that fit, in the order of the page.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Found {
    /// One line an element, with its ref.
    pub lines: Vec<String>,
    /// How many fit: more than `lines` when the limit cut them.
    pub total: usize,
    /// When none fits, what comes nearest.
    pub nearest: Vec<String>,
    /// When none fits and nothing is near, what the page has: `12 link, 3 button`.
    pub has: String,
}

impl Found {
    /// The answer as a caller reads it.
    pub fn text(&self) -> String {
        let mut out = String::new();
        let all = |lines: &[String], out: &mut String| {
            for line in lines {
                out.push_str(line);
                out.push('\n');
            }
        };
        if self.total == 0 {
            out.push_str("nothing found");
            if !self.nearest.is_empty() {
                out.push_str("; nearest:\n");
                all(&self.nearest, &mut out);
            } else if !self.has.is_empty() {
                let _ = writeln!(out, "; the page has {}", self.has);
            } else {
                out.push_str(": browser_snapshot shows what the page has\n");
            }
            return out;
        }
        all(&self.lines, &mut out);
        if self.total > self.lines.len() {
            let _ = writeln!(out, "… {} more: narrow it", self.total - self.lines.len());
        }
        out
    }
}

impl Page {
    /// Looks for the elements that can be operated and fit; for a role that nobody operates, like heading,
    /// the lines that have it.
    pub async fn find(&self, o: &FindOptions) -> Result<Found> {
        if o.text.trim().is_empty() && o.role.trim().is_empty() {
            fail!(Argument, "give text or role to look for");
        }
        let (_, outline) = self.outline().await?;
        Ok(outline.search(o))
    }
}

/// An item as `find` sees it.
struct Seen {
    at: usize,
    /// The nearest item around it that may say which one it is.
    holder: Option<usize>,
    /// The last heading before it.
    heading: Option<usize>,
}

impl Outline {
    pub(crate) fn search(&self, o: &FindOptions) -> Found {
        let limit = if o.limit == 0 { LIMIT } else { o.limit };
        let text = clean(&o.text, INSIDE).to_lowercase();
        let role = o.role.trim().to_lowercase();
        let seen = self.seen();
        let of_role = |s: &&Seen| role.is_empty() || self.items[s.at].role == role;
        let operated = |s: &&Seen| self.items[s.at].number != 0;

        let mut hits: Vec<&Seen> = seen
            .iter()
            .filter(operated)
            .filter(of_role)
            .filter(|s| self.fits(s.at, &text))
            .collect();
        if hits.is_empty() && !role.is_empty() {
            hits = seen
                .iter()
                .filter(of_role)
                .filter(|s| self.fits(s.at, &text))
                .collect();
        }
        let mut names: HashMap<(&str, &str), usize> = HashMap::new();
        for item in self.items.iter().filter(|i| i.number != 0) {
            *names.entry((&item.role, &item.name)).or_default() += 1;
        }
        let line = |s: &&Seen| {
            let item = &self.items[s.at];
            let twice = names
                .get(&(&*item.role, &*item.name))
                .is_some_and(|n| *n > 1);
            self.found(s, twice)
        };
        let mut found = Found {
            total: hits.len(),
            lines: hits.iter().take(limit).map(line).collect(),
            ..Found::default()
        };
        if found.total == 0 {
            found.nearest = self.said(&text);
            let near = self.nearest(&seen, &text, &role);
            found.nearest.extend(near.iter().map(line));
            if found.nearest.is_empty() {
                found.has = self.has();
            }
        }
        found
    }

    fn seen(&self) -> Vec<Seen> {
        let mut seen = Vec::new();
        let mut around: Vec<(usize, usize)> = Vec::new();
        let mut heading = None;
        for (at, item) in self.items.iter().enumerate() {
            while around.last().is_some_and(|(end, _)| *end <= at) {
                around.pop();
            }
            if item.text {
                continue;
            }
            if item.role == "heading" && !item.name.is_empty() {
                heading = Some(at);
            }
            let holder = around.last().map(|(_, holder)| *holder);
            seen.push(Seen {
                at,
                holder,
                heading,
            });
            let holds = matches!(
                &*item.role,
                "listitem" | "row" | "article" | "dialog" | "form" | "region"
            );
            if holds && !self.own(at).is_empty() {
                around.push((item.end as usize, at));
            }
        }
        seen
    }

    fn fits(&self, at: usize, text: &str) -> bool {
        let item = &self.items[at];
        text.is_empty()
            || item.name.to_lowercase().contains(text)
            || item.value.to_lowercase().contains(text)
            || self.fits_inside(at, text)
    }

    /// Whether the runs of text in an element, taken together, hold a text. What is in another element that
    /// can be operated is that one's.
    fn fits_inside(&self, at: usize, text: &str) -> bool {
        if self.items[at].role == "iframe" {
            return false;
        }
        let inside = self
            .inside(at, INSIDE, |i| self.items[i].text)
            .to_lowercase();
        // A word may be put together from pieces, and pieces have no space between them on the page.
        let joined = |s: &str| s.split(' ').collect::<String>();
        !inside.is_empty() && (inside.contains(text) || joined(&inside).contains(&joined(text)))
    }

    /// The names of what an item holds and `wanted` picks, up to about `max` characters, without what is
    /// inside elements that can be operated.
    fn inside(&self, of: usize, max: usize, wanted: impl Fn(usize) -> bool) -> String {
        let mut out = String::new();
        let end = self.items[of].end as usize;
        let mut at = of + 1;
        while at < end && out.len() < max * 4 {
            let item = &self.items[at];
            if item.number != 0 {
                at = item.end as usize;
                continue;
            }
            if !item.name.is_empty() && wanted(at) {
                if !out.is_empty() {
                    out.push(' ');
                }
                out.push_str(&item.name);
            }
            at += 1;
        }
        clean(&out, max)
    }

    /// What a container says of itself, in a few words.
    fn own(&self, at: usize) -> String {
        let says = |i: usize| {
            let item = &self.items[i];
            item.text
                || matches!(
                    &*item.role,
                    "heading" | "paragraph" | "cell" | "rowheader" | "columnheader"
                )
        };
        let own = self.inside(at, PLACE, says);
        if own.is_empty() {
            clean(&self.items[at].name, PLACE)
        } else {
            own
        }
    }

    /// An element's line; where it is, when another has the same role and name.
    fn found(&self, seen: &Seen, twice: bool) -> String {
        let item = &self.items[seen.at];
        let mut line = String::new();
        line.push_str(&item.role);
        if !item.name.is_empty() {
            line.push(' ');
            quote(&item.name, &mut line);
        }
        if item.number != 0 {
            let _ = write!(line, " [ref={}]", self.spell(item.number));
        }
        if twice {
            if let Some(holder) = seen.holder {
                line.push_str(" (in ");
                quote(&self.own(holder), &mut line);
                line.push(')');
            } else if let Some(heading) = seen.heading {
                line.push_str(" (under heading ");
                quote(&self.items[heading].name, &mut line);
                line.push(')');
            }
        }
        line
    }

    /// The first lines that have a text but cannot be operated.
    fn said(&self, text: &str) -> Vec<String> {
        if text.is_empty() {
            return Vec::new();
        }
        let has = |item: &Item| item.number == 0 && item.name.to_lowercase().contains(text);
        let rows = self.rows(Mode::Full, None).into_iter();
        let said = rows
            .filter(|row| has(&self.items[row.at]) || (row.inline && has(&self.items[row.at + 1])));
        said.take(2)
            .map(|row| {
                let mut line = String::new();
                self.write(Row { depth: 0, ..row }, &mut line);
                clean(line.trim_start_matches("- "), 160)
            })
            .collect()
    }

    /// The elements that come nearest to a text and a role that none has.
    fn nearest<'s>(&self, seen: &'s [Seen], text: &str, role: &str) -> Vec<&'s Seen> {
        let wanted = Pieces::of(text);
        let mut near: Vec<(f32, &Seen)> = seen
            .iter()
            .filter(|s| self.items[s.at].number != 0)
            .filter_map(|s| {
                let item = &self.items[s.at];
                let same = !role.is_empty() && item.role == role;
                let mut alike = wanted.alike(&item.name).max(wanted.alike(&item.value));
                if alike < ALIKE {
                    alike = 0.0;
                }
                // The name counts more than the role: what has all of it comes first.
                (alike > 0.0 || same).then_some((alike + if same { 0.3 } else { 0.0 }, s))
            })
            .collect();
        near.sort_by(|a, b| b.0.total_cmp(&a.0));
        near.truncate(NEAREST);
        near.into_iter().map(|(_, s)| s).collect()
    }

    /// How many elements of each role can be operated, the most first.
    fn has(&self) -> String {
        let mut counts: HashMap<&str, usize> = HashMap::new();
        for item in self.items.iter().filter(|i| i.number != 0) {
            *counts.entry(&item.role).or_default() += 1;
        }
        let mut counts: Vec<(&str, usize)> = counts.into_iter().collect();
        counts.sort_by(|a, b| b.1.cmp(&a.1).then(a.0.cmp(b.0)));
        let counts: Vec<String> = counts
            .iter()
            .take(6)
            .map(|(role, n)| format!("{n} {role}"))
            .collect();
        counts.join(", ")
    }
}

/// A text as its pairs of neighbouring letters, sorted: texts that share many are alike, also with a letter
/// wrong or the words in another order.
struct Pieces(Vec<(char, char)>);

impl Pieces {
    fn of(text: &str) -> Pieces {
        let mut pieces = Vec::new();
        for word in text.to_lowercase().split(|c: char| !c.is_alphanumeric()) {
            // The begin of a word counts as a piece too, so that short words have some.
            let mut before = ' ';
            for c in word.chars() {
                pieces.push((before, c));
                before = c;
            }
        }
        pieces.truncate(200);
        pieces.sort_unstable();
        Pieces(pieces)
    }

    /// The share of the pieces that both have, from 0 to 1.
    fn alike(&self, text: &str) -> f32 {
        if self.0.is_empty() || text.is_empty() {
            return 0.0;
        }
        let other = Pieces::of(text);
        let (mut i, mut j, mut both) = (0, 0, 0);
        while i < self.0.len() && j < other.0.len() {
            match self.0[i].cmp(&other.0[j]) {
                std::cmp::Ordering::Less => i += 1,
                std::cmp::Ordering::Greater => j += 1,
                std::cmp::Ordering::Equal => {
                    both += 1;
                    i += 1;
                    j += 1;
                }
            }
        }
        (2 * both) as f32 / (self.0.len() + other.0.len()) as f32
    }
}

#[cfg(test)]
mod tests;
