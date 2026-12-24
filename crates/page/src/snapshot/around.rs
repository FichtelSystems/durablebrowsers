//! The few lines around one element, for an error that has to help.

use std::collections::BTreeSet;
use std::time::Duration;

use crate::Page;
use crate::refs::Element;
use crate::tree;

use super::outline::{Outline, landmark};

/// An error waits no longer than this for them.
const LIMIT: Duration = Duration::from_secs(2);

impl Page {
    /// The lines of the page around an element, for an error that has to help: at most `lines` of them.
    /// `None` when the element is not to be seen on the page.
    pub(crate) async fn around(&self, element: &Element, lines: usize) -> Option<String> {
        let read = tree::fetch_frame(self, &element.frame);
        let sources = tokio::time::timeout(LIMIT, read).await.ok()?.ok()?;
        let (_, outline) = self.outline_of(&sources).ok()?;
        outline.around(outline.find(element.number)?, lines)
    }
}

impl Outline {
    /// An item's line with the lines that say where it is and those of its neighbours.
    pub(crate) fn around(&self, at: usize, lines: usize) -> Option<String> {
        if lines == 0 {
            return None;
        }
        let mut chosen = BTreeSet::from([at]);
        let above = self.above(at);
        // Neighbours need room too.
        let places = (lines - 1).div_ceil(2);
        let named = above.iter().rev().copied();
        let mut named = named.filter(|a| landmark(&self.items[*a].role));
        let nearest = named.next().into_iter().chain(self.heading(at, &above));
        chosen.extend(nearest.chain(named).take(places));
        for at in self.neighbours(at, &above) {
            if chosen.len() >= lines {
                break;
            }
            chosen.insert(at);
        }

        let mut text = String::new();
        let mut around: Vec<usize> = Vec::new();
        for at in chosen {
            while around.last().is_some_and(|end| *end <= at) {
                around.pop();
            }
            self.line(at, around.len(), self.inline(at), &mut text);
            text.push('\n');
            around.push(self.items[at].end as usize);
        }
        Some(text)
    }

    /// The items around one, the outermost first.
    fn above(&self, of: usize) -> Vec<usize> {
        let mut above = Vec::new();
        let mut at = 0;
        while at < of {
            let end = self.items[at].end as usize;
            if end > of {
                above.push(at);
                at += 1;
            } else {
                at = end;
            }
        }
        above
    }

    /// The last heading before an item, inside the nearest place it is in.
    fn heading(&self, at: usize, above: &[usize]) -> Option<usize> {
        let place = above.iter().rev().find(|a| landmark(&self.items[**a].role));
        let first = place.map_or(0, |p| p + 1);
        (first..at)
            .rev()
            .find(|i| self.items[*i].role == "heading" && !above.contains(i))
    }

    /// What stands beside an item, the nearest first; when it stands alone, what is beside the item
    /// around it.
    fn neighbours(&self, at: usize, above: &[usize]) -> Vec<usize> {
        let (mut own, mut above) = (at, above);
        loop {
            let parent = above.last().copied();
            let kids: Vec<usize> = self.kids(parent).collect();
            let Some((last, rest)) = above.split_last().filter(|_| kids.len() < 2) else {
                let place = kids.iter().position(|k| *k == own).unwrap_or(0);
                let mut beside: Vec<(usize, usize)> = kids
                    .iter()
                    .enumerate()
                    .filter(|(i, _)| *i != place)
                    .map(|(i, kid)| (i.abs_diff(place), *kid))
                    .collect();
                beside.sort_by_key(|(far, _)| *far);
                return beside
                    .into_iter()
                    .filter_map(|(_, kid)| self.telling(kid))
                    .collect();
            };
            (own, above) = (*last, rest);
        }
    }

    /// The first line of an item that says something: a row of a table is known by its first cell.
    fn telling(&self, at: usize) -> Option<usize> {
        (at..self.items[at].end as usize).find(|i| {
            let item = &self.items[*i];
            item.number != 0 || !item.name.is_empty() || !item.value.is_empty() || self.inline(*i)
        })
    }
}
