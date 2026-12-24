//! Finding what must not be shown in a text, in one pass however many forms there are: a page decides how
//! long its texts are and how often they come.

use std::borrow::Cow;
use std::ops::Range;

use aho_corasick::{AhoCorasick, AhoCorasickKind};

use super::book::MASK;
use super::forms::{Form, Of, forms};

/// Bytes of a form that are looked for; a longer one is compared from there on.
const HEAD: usize = 64;
/// How much of a secret at the end of a text that was cut is taken for a part of it, in characters.
const PART: usize = 3;
/// The cuts of one text that are looked at: what a page writes may be nothing but dots.
const CUTS: usize = 200;
/// The most bytes of one character.
const CHAR: usize = 4;

pub(super) struct Masks {
    forms: Vec<Form>,
    heads: AhoCorasick,
    /// How forms begin, and how they end, that from the last byte on.
    starts: Vec<Vec<u8>>,
    ends: Vec<Vec<u8>>,
    longest: usize,
}

impl Masks {
    /// `None` when nothing of the texts is masked.
    pub(super) fn of<'a>(texts: impl Iterator<Item = (&'a str, Of)>) -> Option<Masks> {
        let mut all: Vec<Form> = texts.flat_map(|(text, of)| forms(text, of)).collect();
        all.sort_by(|a, b| (&a.text, b.of).cmp(&(&b.text, a.of)));
        all.dedup_by(|a, b| a.text == b.text);
        let heads = AhoCorasick::builder()
            .kind(Some(AhoCorasickKind::ContiguousNFA))
            .build(all.iter().map(|f| head(&f.text)))
            .ok()?;
        let longest = all.iter().map(|f| f.text.len()).max()?;
        let whole = || all.iter().filter(|f| !f.alone).map(|f| f.text.bytes());
        let starts = edges(whole().map(|text| text.take(HEAD).collect()));
        let ends = edges(whole().map(|text| text.rev().take(HEAD).collect()));
        Some(Masks {
            starts,
            ends,
            forms: all,
            heads,
            longest,
        })
    }

    /// Where a text has a form, and whose it is.
    fn found<'a>(&'a self, text: &'a str) -> impl Iterator<Item = (Range<usize>, Of)> + 'a {
        self.heads.find_overlapping_iter(text).filter_map(|m| {
            let form = &self.forms[m.pattern().as_usize()];
            let mut end = m.end();
            if form.text.len() > HEAD {
                end = m.start() + same(&text.as_bytes()[m.start()..], form.text.as_bytes());
                end = floor(text, end);
            }
            let stands = !form.alone || {
                let before = text[..m.start()].chars().next_back();
                let after = text[end..].chars().next();
                !before.into_iter().chain(after).any(char::is_alphanumeric)
            };
            stands.then_some((m.start()..end, form.of))
        })
    }

    pub(super) fn has_stored_or_name(&self, text: &str) -> bool {
        self.found(text).any(|(_, of)| of != Of::Typed)
    }

    pub(super) fn has_stored(&self, text: &str) -> bool {
        self.found(text).any(|(_, of)| of == Of::Secret)
    }

    /// Whether the letters of a stored secret are in a text, also where [`has_stored`](Masks::has_stored)
    /// would see a part of another word.
    pub(super) fn may_have_stored(&self, text: &str) -> bool {
        let mut heads = self.heads.find_overlapping_iter(text);
        heads.any(|m| self.forms[m.pattern().as_usize()].of == Of::Secret)
    }

    /// `None` when there is nothing to take out.
    pub(super) fn scrub(&self, text: &str) -> Option<String> {
        self.without(text, |_| true)
    }

    /// [`scrub`](Masks::scrub) for what is stored alone.
    pub(super) fn scrub_stored(&self, text: &str) -> Option<String> {
        self.without(text, |of| of != Of::Typed)
    }

    fn without(&self, text: &str, which: impl Fn(Of) -> bool) -> Option<String> {
        let found = self.found(text).filter(|(_, of)| which(*of));
        let mut found: Vec<Range<usize>> = found.map(|(at, _)| at).collect();
        if found.is_empty() {
            return None;
        }
        found.sort_by_key(|at| at.start);
        let mut out = String::with_capacity(text.len());
        // Those that overlap go as one.
        let mut end = 0;
        for at in found {
            if at.start >= end {
                out.push_str(&text[end..at.start]);
                out.push_str(MASK);
            }
            end = end.max(at.end);
        }
        out.push_str(&text[end..]);
        Some(out)
    }

    pub(super) fn reach(&self) -> usize {
        self.longest + CHAR
    }

    /// In what is no text the shortest secrets are left alone: they are in it by chance.
    pub(super) fn scrub_part(&self, bytes: &[u8], part: Range<usize>) -> Vec<u8> {
        let is_text = is_text(bytes);
        let found = self.heads.find_overlapping_iter(bytes).filter_map(|m| {
            let form = &self.forms[m.pattern().as_usize()];
            let start = m.start();
            let end = if form.text.len() > HEAD {
                start + same(&bytes[start..], form.text.as_bytes())
            } else {
                m.end()
            };
            let stands = !form.alone || (is_text && !has_neighbour(bytes, start, end));
            stands.then_some(start..end)
        });
        let mut found: Vec<Range<usize>> = found.collect();
        found.sort_by_key(|f| f.start);
        let mut out = Vec::with_capacity(part.len());
        let mut from = part.start;
        let mut masked_to = 0;
        for f in found {
            if f.end <= part.start || f.start >= part.end {
                continue;
            }
            if f.start > from {
                out.extend_from_slice(&bytes[from..f.start]);
            }
            // One that lies in or over the last is a part of the same mask.
            if f.start >= masked_to {
                out.extend_from_slice(MASK.as_bytes());
            }
            masked_to = masked_to.max(f.end);
            from = from.max(f.end);
        }
        if from < part.end {
            out.extend_from_slice(&bytes[from..part.end]);
        }
        out
    }

    /// The start of a text that decides its first `max` characters, `…` behind it when it is cut.
    pub(super) fn start<'a>(&self, text: &'a str, max: usize) -> Cow<'a, str> {
        let most = max.saturating_mul(4).saturating_add(self.longest);
        if text.len() <= most {
            return Cow::Borrowed(text);
        }
        Cow::Owned(format!("{}…", &text[..floor(text, most)]))
    }

    /// Takes parts of a form out that stand beside a cut.
    pub(super) fn scrub_parts(&self, text: &str) -> String {
        let mut out = String::with_capacity(text.len());
        let mut rest = text;
        for n in 0..=CUTS {
            let cut = [
                rest.find('…').map(|i| (i, '…'.len_utf8())),
                rest.find("...").map(|i| (i, 3)),
            ]
            .into_iter()
            .flatten()
            .min();
            let (mut piece, mark) = match cut {
                Some((at, len)) => (&rest[..at], &rest[at..at + len]),
                None => (rest, ""),
            };
            rest = &rest[piece.len() + mark.len()..];
            if n > 0
                && let Some(part) = self.part(piece, false)
            {
                out.push_str(MASK);
                piece = &piece[part..];
            }
            match self.part(piece, true).filter(|_| !mark.is_empty()) {
                Some(part) => {
                    out.push_str(&piece[..piece.len() - part]);
                    out.push_str(MASK);
                }
                None => out.push_str(piece),
            }
            out.push_str(mark);
            if mark.is_empty() {
                return out;
            }
        }
        out.push_str(rest);
        out
    }

    /// How many bytes at the end (or the start) of a text are the start (or the end) of a secret.
    fn part(&self, text: &str, at_end: bool) -> Option<usize> {
        let forms = self.forms.iter().filter(|f| !f.alone);
        let long = forms
            .filter(|f| f.text.len() > HEAD && text.len() >= HEAD)
            .filter_map(|f| long_part(text, &f.text, at_end))
            .max();
        long.max(self.short_part(text, at_end))
    }

    /// [`part`](Masks::part) of at most `HEAD` bytes.
    fn short_part(&self, text: &str, at_end: bool) -> Option<usize> {
        let edges = if at_end { &self.starts } else { &self.ends };
        (PART..=HEAD.min(text.len())).rev().find(|len| {
            let part = if at_end {
                text.get(text.len() - len..)
            } else {
                text.get(..*len)
            };
            let Some(part) = part.filter(|part| part.chars().count() >= PART) else {
                return false;
            };
            let mut part = part.as_bytes().to_vec();
            if !at_end {
                part.reverse();
            }
            let next = edges.partition_point(|edge| *edge < part);
            edges.get(next).is_some_and(|edge| edge.starts_with(&part))
        })
    }
}

/// So much of one text as `HEAD` bytes is no chance: all that is the same beside it goes.
fn long_part(text: &str, form: &str, at_end: bool) -> Option<usize> {
    let (t, f) = (text.as_bytes(), form.as_bytes());
    let near = if at_end {
        &t[t.len() - HEAD..]
    } else {
        &t[..HEAD]
    };
    let at = f.windows(HEAD).position(|w| w == near)?;
    Some(if at_end {
        let before = t.iter().rev().zip(f[..at + HEAD].iter().rev());
        let len = before.take_while(|(a, b)| a == b).count();
        text.len() - ceil(text, text.len() - len)
    } else {
        floor(text, same(t, &f[at..]))
    })
}

/// The bytes that each begins with, sorted, so that a part of one is found without a look at all of them.
fn edges(texts: impl Iterator<Item = Vec<u8>>) -> Vec<Vec<u8>> {
    let mut edges: Vec<Vec<u8>> = texts.collect();
    edges.sort();
    edges.dedup();
    edges
}

/// Whether bytes that were cut out of a file anywhere are text.
fn is_text(bytes: &[u8]) -> bool {
    // What a cut left of a letter.
    let start = bytes
        .iter()
        .take(CHAR - 1)
        .take_while(|b| **b & 0xC0 == 0x80);
    match std::str::from_utf8(&bytes[start.count()..]) {
        Ok(_) => true,
        Err(e) => e.error_len().is_none(),
    }
}

/// Whether a letter or a digit stands directly beside a place in a text.
fn has_neighbour(bytes: &[u8], start: usize, end: usize) -> bool {
    let before = String::from_utf8_lossy(&bytes[start.saturating_sub(CHAR)..start]);
    let after = String::from_utf8_lossy(&bytes[end..bytes.len().min(end + CHAR)]);
    [before.chars().next_back(), after.chars().next()]
        .iter()
        .flatten()
        .any(|c| c.is_alphanumeric())
}

fn head(form: &str) -> &str {
    &form[..floor(form, HEAD)]
}

/// How many bytes both begin with.
fn same(a: &[u8], b: &[u8]) -> usize {
    a.iter().zip(b).take_while(|(a, b)| a == b).count()
}

fn floor(text: &str, at: usize) -> usize {
    let at = at.min(text.len());
    (0..=at)
        .rev()
        .find(|i| text.is_char_boundary(*i))
        .unwrap_or(0)
}

fn ceil(text: &str, at: usize) -> usize {
    (at..text.len())
        .find(|i| text.is_char_boundary(*i))
        .unwrap_or(text.len())
}
