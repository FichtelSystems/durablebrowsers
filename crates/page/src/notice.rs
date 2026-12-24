//! What happened beside the page's own content, one line each, said once in the next answer: a new tab, a
//! download, a request that was refused.

use std::collections::BTreeMap;

use crate::{Page, clean};

/// The most lines one answer has.
const LINES: usize = 5;
const LINE: usize = 240;

#[derive(Default)]
pub(crate) struct Notices {
    lines: Vec<Line>,
    /// Requests that an address rule stopped since the last answer, by the reason.
    stops: BTreeMap<String, usize>,
}

struct Line {
    /// Lines that count one thing have its name: a later count takes the place of the earlier.
    key: Option<&'static str>,
    count: usize,
    text: String,
}

impl Page {
    /// Says a line in the next answer.
    pub fn notice(&self, line: &str) {
        let text = clean(&self.scrub(line), LINE);
        let mut notices = self.0.notices.lock();
        if !text.is_empty() && notices.lines.len() < LINES {
            notices.lines.push(Line {
                key: None,
                count: 1,
                text,
            });
        }
    }

    /// [`notice`](Page::notice) for something that may happen many times before it is said: it is one line
    /// that counts.
    pub(crate) fn notice_count(&self, key: &'static str, line: impl Fn(usize) -> String) {
        let mut notices = self.0.notices.lock();
        let known = notices.lines.iter_mut().find(|l| l.key == Some(key));
        if let Some(known) = known {
            known.count += 1;
            known.text = clean(&line(known.count), LINE);
            return;
        }
        // A count is worth more than the last line.
        if notices.lines.len() == LINES {
            notices.lines.pop();
        }
        let text = clean(&line(1), LINE);
        notices.lines.push(Line {
            key: Some(key),
            count: 1,
            text,
        });
    }

    /// What no answer has said yet.
    pub fn take_notices(&self) -> Vec<String> {
        let stops = self.take_stops();
        let mut notices = self.0.notices.lock();
        std::mem::take(&mut notices.lines)
            .into_iter()
            .map(|l| l.text)
            .chain(stops)
            .collect()
    }

    /// A request of the page was refused.
    pub(crate) fn stopped(&self, why: &str) {
        let mut notices = self.0.notices.lock();
        if notices.stops.len() < 20 || notices.stops.contains_key(why) {
            *notices.stops.entry(why.to_string()).or_default() += 1;
        }
    }

    /// The refused requests that were not said yet, as one line.
    pub(crate) fn take_stops(&self) -> Option<String> {
        let stops = std::mem::take(&mut self.0.notices.lock().stops);
        let (first, count) = stops.iter().next()?;
        let total: usize = stops.values().sum();
        Some(match total {
            1 => first.clone(),
            _ if stops.len() == 1 => format!("{first} ({count} requests)"),
            n => format!("{first} (and {} other requests)", n - count),
        })
    }
}
