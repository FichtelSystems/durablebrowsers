//! A bounded list of what happened, numbered from 1, that a reader follows.

use std::collections::VecDeque;
use std::time::Duration;

const LIMIT: usize = 50;
const MOST: usize = 200;

/// A part of what was recorded, a line each: `#12 …`.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct Logged {
    pub lines: Vec<String>,
    /// How many more match.
    pub more: usize,
    /// What to give as `since` to go on.
    pub next: usize,
    /// How many were dropped, for want of room, that this reader never saw.
    pub missed: usize,
}

struct Entry<T> {
    number: usize,
    size: usize,
    what: T,
}

pub(crate) struct Feed<T> {
    entries: VecDeque<Entry<T>>,
    bytes: usize,
    last: usize,
    /// The last one the reader without a number of its own has seen.
    mark: usize,
    /// The last one anybody has seen.
    shown: usize,
    most: usize,
    most_bytes: usize,
}

impl<T> Feed<T> {
    pub(crate) fn new(most: usize, most_bytes: usize) -> Feed<T> {
        Feed {
            entries: VecDeque::new(),
            bytes: 0,
            last: 0,
            mark: 0,
            shown: 0,
            most,
            most_bytes,
        }
    }

    /// Adds an entry, and answers with its number and what had to go for it.
    pub(crate) fn add(&mut self, what: T, size: usize) -> (usize, Vec<T>) {
        self.last += 1;
        self.bytes += size;
        self.entries.push_back(Entry {
            number: self.last,
            size,
            what,
        });
        let mut gone = vec![];
        while self.entries.len() > 1
            && (self.entries.len() > self.most || self.bytes > self.most_bytes)
        {
            let Some(old) = self.entries.pop_front() else {
                break;
            };
            self.bytes -= old.size;
            gone.push(old.what);
        }
        (self.last, gone)
    }

    pub(crate) fn get(&mut self, number: usize) -> Option<&mut T> {
        let first = self.entries.front()?.number;
        let entry = self.entries.get_mut(number.checked_sub(first)?)?;
        Some(&mut entry.what)
    }

    /// The newest entries that nobody has seen, the newest first.
    pub(crate) fn unseen(&mut self) -> impl Iterator<Item = &mut T> {
        let shown = self.shown;
        let unseen = self.entries.iter_mut().rev();
        unseen
            .take_while(move |e| e.number > shown)
            .map(|e| &mut e.what)
    }

    /// The entries after `since` (without it, after the last read) that `wanted` takes.
    pub(crate) fn read(
        &mut self,
        since: Option<usize>,
        limit: usize,
        wanted: impl Fn(&T) -> bool,
        line: impl Fn(&T) -> String,
    ) -> Logged {
        let limit = if limit == 0 { LIMIT } else { limit.min(MOST) };
        let from = since.unwrap_or(self.mark);
        let first = self.entries.front().map_or(self.last + 1, |e| e.number);
        let mut read = Logged {
            next: self.last,
            missed: (first - 1).saturating_sub(from),
            ..Logged::default()
        };
        let mut seen = from;
        for entry in self.entries.iter().filter(|e| e.number > from) {
            if !wanted(&entry.what) {
                continue;
            }
            if read.lines.len() == limit {
                read.more += 1;
                continue;
            }
            read.lines
                .push(format!("#{} {}", entry.number, line(&entry.what)));
            seen = entry.number;
        }
        if read.more > 0 {
            read.next = seen;
        }
        if since.is_none() {
            self.mark = read.next;
        }
        self.shown = self.shown.max(read.next);
        read
    }

    #[cfg(test)]
    pub(crate) fn size(&self) -> (usize, usize) {
        (self.entries.len(), self.bytes)
    }
}

/// `12 s ago`.
pub(crate) fn ago(past: Duration) -> String {
    let seconds = past.as_secs();
    match seconds {
        0..60 => format!("{seconds} s ago"),
        60..3600 => format!("{} min ago", seconds / 60),
        3600..172_800 => format!("{} h ago", seconds / 3600),
        _ => format!("{} d ago", seconds / 86_400),
    }
}
