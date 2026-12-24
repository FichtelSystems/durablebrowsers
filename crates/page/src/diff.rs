//! What changed between two snapshots of one document.

mod matching;

use std::collections::HashMap;
use std::fmt::Write;
use std::hash::{DefaultHasher, Hash, Hasher};

use crate::snapshot::outline::Outline;
use crate::snapshot::rows::Row;
use crate::snapshot::{Mode, SnapshotOptions, Text};
use matching::{Keys, pairs};

/// What an answer after an action holds of what changed. Beyond either it shows the part that changed most
/// and says how to see the rest.
const LINES: usize = 30;
const CHARS: usize = 2000;
/// How many lines that went away are named; more are counted.
const NAMED: usize = 3;

/// The whole page, for a document that the agent has not seen.
pub(crate) fn whole(now: &Outline) -> Text {
    now.cut(&now.rows(Mode::Full, None), &SnapshotOptions::default())
}

/// What is different, `None` when nothing is. It is never longer than the page itself.
pub(crate) fn changes(before: &Outline, now: &Outline) -> Option<Text> {
    let mut differ = Differ {
        old: Side::of(before),
        new: Side::of(now),
        marks: Vec::new(),
        changed: 0,
        gone: Vec::new(),
        gone_lines: 0,
        moved: 0,
        dialogs: Vec::new(),
    };
    differ.children(None, None);
    let answer = differ.answer()?;
    let whole = whole(now);
    if !whole.text.is_empty() && whole.text.len() < answer.text.len() {
        return Some(whole);
    }
    Some(answer)
}

/// An outline with what its items are compared by.
struct Side<'a> {
    outline: &'a Outline,
    /// Each item's line, as a hash.
    lines: Vec<u64>,
    keys: Vec<Keys>,
    refs: HashMap<u32, usize>,
}

fn hash(of: impl Hash) -> u64 {
    let mut hasher = DefaultHasher::new();
    of.hash(&mut hasher);
    hasher.finish()
}

impl<'a> Side<'a> {
    fn of(outline: &'a Outline) -> Side<'a> {
        let count = outline.items.len();
        let mut lines = Vec::with_capacity(count);
        let mut line = String::new();
        let mut refs = HashMap::new();
        for (at, item) in outline.items.iter().enumerate() {
            line.clear();
            outline.line(at, 0, outline.inline(at), &mut line);
            lines.push(hash(&line));
            if item.number != 0 {
                refs.insert(item.number, at);
            }
        }
        let mut keys: Vec<Keys> = vec![[0; 3]; count];
        for (at, item) in outline.items.iter().enumerate().rev() {
            let mut tree = DefaultHasher::new();
            lines[at].hash(&mut tree);
            for kid in outline.kids(Some(at)) {
                keys[kid][0].hash(&mut tree);
            }
            let same = match item.number {
                0 if item.text => hash("text"),
                0 => hash((&item.role, &item.name)),
                number => hash(number),
            };
            let kind = hash((&item.role, item.text, item.number == 0));
            keys[at] = [tree.finish(), same, kind];
        }
        Side {
            outline,
            lines,
            keys,
            refs,
        }
    }

    fn row(&self, at: usize) -> Row {
        Row {
            at,
            depth: self.outline.items[at].depth as usize,
            inline: self.outline.inline(at),
        }
    }

    fn keys_of(&self, kids: &[usize]) -> Vec<Keys> {
        kids.iter().map(|kid| self.keys[*kid]).collect()
    }

    /// Whether the item with this ref, and all it holds, is as it was on the other side.
    fn same_ref(&self, number: u32, tree: u64) -> bool {
        number != 0
            && self
                .refs
                .get(&number)
                .is_some_and(|at| self.keys[*at][0] == tree)
    }
}

/// A line of the new page in the answer: one that is new or changed, or the one above it, for its place.
struct Mark {
    at: usize,
    changed: bool,
}

struct Differ<'a> {
    old: Side<'a>,
    new: Side<'a>,
    /// In the order of the page.
    marks: Vec<Mark>,
    changed: usize,
    /// The first lines that went away.
    gone: Vec<String>,
    gone_lines: usize,
    moved: usize,
    /// Dialogs that were not there before.
    dialogs: Vec<usize>,
}

impl Differ<'_> {
    /// Compares what two items hold that are the same one.
    fn children(&mut self, old: Option<usize>, new: Option<usize>) {
        let old_kids: Vec<usize> = self.old.outline.kids(old).collect();
        let new_kids: Vec<usize> = self.new.outline.kids(new).collect();
        let pair = pairs(&self.old.keys_of(&old_kids), &self.new.keys_of(&new_kids));

        let mut kept = vec![false; old_kids.len()];
        pair.iter().flatten().for_each(|o| kept[*o] = true);
        for (at, _) in old_kids.iter().zip(kept).filter(|(_, kept)| !kept) {
            let number = self.old.outline.items[*at].number;
            if !self.new.same_ref(number, self.old.keys[*at][0]) {
                self.went(*at);
            }
        }

        let mut shown = false; // the line before is in the answer
        for (i, at) in new_kids.iter().copied().enumerate() {
            let place = i.checked_sub(1).map(|i| new_kids[i]).or(new);
            let Some(was) = pair[i].map(|o| old_kids[o]) else {
                let number = self.new.outline.items[at].number;
                if self.old.same_ref(number, self.new.keys[at][0]) {
                    self.moved += self.new.outline.rows(Mode::Full, Some(at)).len();
                    shown = false;
                } else {
                    self.place(place, &mut shown);
                    self.came(at);
                }
                continue;
            };
            if self.old.keys[was][0] == self.new.keys[at][0] {
                shown = false;
                continue;
            }
            let inline = self.new.outline.inline(at);
            if self.old.lines[was] != self.new.lines[at] {
                self.place(place, &mut shown);
                self.mark(at);
                if !inline || !self.old.outline.inline(was) {
                    self.children(Some(was), Some(at));
                }
            } else {
                if !inline {
                    self.children(Some(was), Some(at));
                }
                shown = false;
            }
        }
    }

    fn went(&mut self, at: usize) {
        let outline = self.old.outline;
        let rows = outline.rows(Mode::Full, Some(at));
        self.gone_lines += rows.len();
        for row in rows.iter().take(NAMED - self.gone.len().min(NAMED)) {
            let mut line = String::new();
            outline.write(Row { depth: 1, ..*row }, &mut line);
            self.gone.push(line);
        }
    }

    fn came(&mut self, at: usize) {
        for row in self.new.outline.rows(Mode::Full, Some(at)) {
            self.mark(row.at);
            let role = &*self.new.outline.items[row.at].role;
            if matches!(role, "dialog" | "alertdialog") {
                self.dialogs.push(row.at);
            }
        }
    }

    fn mark(&mut self, at: usize) {
        self.changed += 1;
        self.marks.push(Mark { at, changed: true });
    }

    /// Shows the line above a change, unless the lines that are there already say where it is.
    fn place(&mut self, at: Option<usize>, shown: &mut bool) {
        if std::mem::replace(shown, true) {
            return;
        }
        if let Some(at) = at
            && self.marks.last().is_none_or(|last| last.at < at)
        {
            self.marks.push(Mark { at, changed: false });
        }
    }

    fn write(&self, mark: &Mark, out: &mut String) {
        out.push_str(if mark.changed { "+ " } else { "  " });
        self.new.outline.write(self.new.row(mark.at), out);
        out.push('\n');
    }

    fn answer(&self) -> Option<Text> {
        if self.marks.is_empty() && self.gone_lines == 0 && self.moved == 0 {
            return None;
        }
        let mut text = String::new();
        for at in self.dialogs.iter().take(NAMED) {
            text.push_str("a dialog opened: ");
            let row = Row {
                depth: 0,
                ..self.new.row(*at)
            };
            let mut line = String::new();
            self.new.outline.write(row, &mut line);
            text.push_str(line.trim_start_matches("- "));
            text.push('\n');
        }
        let mut lines = String::new();
        if self.changed <= LINES && self.marks.len() <= 2 * LINES {
            self.marks.iter().for_each(|m| self.write(m, &mut lines));
        }
        if lines.len() > CHARS || (lines.is_empty() && !self.marks.is_empty()) {
            return Some(self.most(text));
        }
        if !lines.is_empty() {
            text.push_str("changed:\n");
            text.push_str(&lines);
        }
        if self.gone_lines > NAMED {
            let _ = writeln!(text, "{} lines went away", self.gone_lines);
        } else if self.gone_lines > 0 {
            text.push_str("went away:\n");
            for line in &self.gone {
                text.push_str(line);
                text.push('\n');
            }
        }
        if self.moved > 0 {
            let _ = writeln!(text, "{} lines moved", self.moved);
        }
        Some(Text {
            text,
            more: 0,
            next: 0,
        })
    }

    /// The answer when too much changed to say all of it: the part of the page that changed most.
    fn most(&self, mut text: String) -> Text {
        let _ = writeln!(
            text,
            "much changed on the page ({} lines new or changed, {} went away), most of it here:",
            self.changed, self.gone_lines
        );
        let (first, end) = self.busiest();
        let mut from = self.marks.partition_point(|m| m.at < first);
        if from > 0 && !self.marks[from - 1].changed {
            from -= 1;
        }
        let (mut shown, mut chars) = (0, 0);
        let mut places = String::new();
        let mut to = from;
        for mark in self.marks[from..].iter().take_while(|m| m.at < end) {
            let mut line = String::new();
            self.write(mark, &mut line);
            chars += line.len();
            if shown == LINES || chars > CHARS {
                break;
            }
            to += 1;
            // A line that only says a place waits for the change after it.
            places.push_str(&line);
            if mark.changed {
                shown += 1;
                text.push_str(&std::mem::take(&mut places));
            }
        }
        let outside = self.marks[..from].iter().chain(&self.marks[to..]);
        let more = self.changed - shown;
        let mut next = 0;
        if let Some(mark) = outside.into_iter().find(|m| m.changed) {
            let rows = self.new.outline.rows(Mode::Full, None);
            next = rows.partition_point(|row| row.at < mark.at);
            let _ = writeln!(
                text,
                "… {more} more changed lines: browser_snapshot {{\"offset\": {next}}}"
            );
        }
        Text { text, more, next }
    }

    /// The items of the smallest part of the page that holds most of what changed.
    fn busiest(&self) -> (usize, usize) {
        let outline = self.new.outline;
        let changed: Vec<usize> = self
            .marks
            .iter()
            .filter(|m| m.changed)
            .map(|m| m.at)
            .collect();
        let below = |at: usize| changed.partition_point(|c| *c < at);
        let mut part = None;
        let mut all = changed.len();
        let mut range = (0, outline.items.len());
        loop {
            let mut most = (0, 0);
            for kid in outline.kids(part) {
                let count = below(outline.items[kid].end as usize) - below(kid);
                if count > most.0 {
                    most = (count, kid);
                }
            }
            let (count, kid) = most;
            if count == 0 || (count < LINES && count * 3 < all * 2) {
                return range;
            }
            part = Some(kid);
            all = count;
            range = (kid, outline.items[kid].end as usize);
        }
    }
}

#[cfg(test)]
mod tests;
