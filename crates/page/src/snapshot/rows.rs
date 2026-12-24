//! Which lines of an outline an answer has, and where it is cut.

use std::collections::HashMap;
use std::fmt::Write;

use super::outline::{Outline, landmark};
use super::{MAX_CHARS, Mode, SnapshotOptions, Text};

#[derive(Clone, Copy)]
pub(crate) struct Row {
    /// The item.
    pub(crate) at: usize,
    pub(crate) depth: usize,
    /// Its one run of text stands on its line.
    pub(crate) inline: bool,
}

impl Outline {
    /// The lines of a mode, of the whole page or of one item and what it holds.
    pub(crate) fn rows(&self, mode: Mode, part: Option<usize>) -> Vec<Row> {
        let (first, end) = match part {
            Some(part) => (part, self.items[part].end as usize),
            None => (0, self.items.len()),
        };
        match mode {
            Mode::Full => self.all(first, end),
            Mode::Interactive => self.interactive(first, end),
        }
    }

    fn all(&self, first: usize, end: usize) -> Vec<Row> {
        let top = self.items.get(first).map_or(0, |i| i.depth);
        let mut rows = Vec::with_capacity(end - first);
        let mut at = first;
        while at < end {
            let inline = self.inline(at);
            rows.push(Row {
                at,
                depth: (self.items[at].depth - top) as usize,
                inline,
            });
            at += if inline { 2 } else { 1 };
        }
        rows
    }

    /// What can be operated and the headings, with the landmarks that hold any of them.
    fn interactive(&self, first: usize, end: usize) -> Vec<Row> {
        // How many are kept from an item on: a landmark is kept when one inside it is.
        let mut from = vec![0u32; end - first + 1];
        for at in (first..end).rev() {
            let item = &self.items[at];
            let after = from[at + 1 - first];
            let inside = after - from[item.end as usize - first];
            let kept = !item.text
                && (item.number != 0
                    || item.role == "heading"
                    || (inside > 0 && landmark(&item.role)));
            from[at - first] = after + u32::from(kept);
        }
        let mut rows = Vec::new();
        let mut around: Vec<usize> = Vec::new();
        for at in first..end {
            while around.last().is_some_and(|end| *end <= at) {
                around.pop();
            }
            if from[at - first] > from[at + 1 - first] {
                rows.push(Row {
                    at,
                    depth: around.len(),
                    inline: false,
                });
                around.push(self.items[at].end as usize);
            }
        }
        rows
    }

    pub(crate) fn write(&self, row: Row, out: &mut String) {
        self.line(row.at, row.depth, row.inline, out);
    }

    /// The rows an answer has room for. One that is cut says in its last line what follows and how to go on.
    pub(crate) fn cut(&self, rows: &[Row], o: &SnapshotOptions) -> Text {
        let max = if o.max_chars == 0 {
            MAX_CHARS
        } else {
            o.max_chars
        };
        if o.offset > 0 && o.offset >= rows.len() {
            return Text {
                text: format!(
                    "nothing from line {} on: there are {} lines\n",
                    o.offset,
                    rows.len()
                ),
                more: 0,
                next: rows.len(),
            };
        }
        let mut text = String::new();
        let mut next = o.offset;
        for row in &rows[next..] {
            let before = text.len();
            self.write(*row, &mut text);
            text.push('\n');
            if text.len() > max && before > 0 {
                text.truncate(before);
                break;
            }
            next += 1;
        }
        let left = &rows[next..];
        if !left.is_empty() {
            let _ = writeln!(
                text,
                "… {} more lines ({}): browser_snapshot {}",
                left.len(),
                self.kinds(left),
                again(o, next)
            );
        }
        Text {
            text,
            more: left.len(),
            next,
        }
    }

    /// `598 link, 598 listitem, 4 other`
    fn kinds(&self, rows: &[Row]) -> String {
        let mut counts: HashMap<&str, usize> = HashMap::new();
        for row in rows {
            let item = &self.items[row.at];
            let kind = if item.text { "text" } else { &item.role };
            *counts.entry(kind).or_default() += 1;
        }
        let mut counts: Vec<(&str, usize)> = counts.into_iter().collect();
        counts.sort_by(|a, b| b.1.cmp(&a.1).then(a.0.cmp(b.0)));
        let other: usize = counts.iter().skip(3).map(|(_, n)| n).sum();
        counts.truncate(3);
        if other > 0 {
            counts.push(("other", other));
        }
        let counts: Vec<String> = counts.iter().map(|(k, n)| format!("{n} {k}")).collect();
        counts.join(", ")
    }
}

/// The arguments that show the lines from `offset` on in the same way.
fn again(o: &SnapshotOptions, offset: usize) -> String {
    let mut args = format!("{{\"offset\": {offset}");
    if o.mode == Mode::Interactive {
        args.push_str(", \"mode\": \"interactive\"");
    }
    if let Some(part) = &o.part {
        let _ = write!(args, ", \"ref\": {}", serde_json::Value::from(&**part));
    }
    if o.max_chars != 0 && o.max_chars != MAX_CHARS {
        let _ = write!(args, ", \"maxChars\": {}", o.max_chars);
    }
    args.push('}');
    args
}
