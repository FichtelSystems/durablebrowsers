//! A PDF's objects, found by scanning the file: a broken cross-reference table does not matter.

use std::cell::{Cell, RefCell};
use std::collections::HashMap;
use std::rc::Rc;
use std::time::Instant;

use super::filters::{Predictor, unpack};
use super::font::Font;
use super::lexer::{Dict, Lexer, Value, is_space};

const OBJECTS: usize = 500_000;
/// The most values all objects are made of.
const VALUES: usize = 4 << 20;
/// One stream, and all of a file, unpacked.
const STREAM: usize = 32 << 20;
const STREAMS: usize = 256 << 20;
const FILTERS: usize = 8;

pub(super) struct Document<'b> {
    bytes: &'b [u8],
    objects: HashMap<u32, Value>,
    values: usize,
    end: Instant,
    unpacked: Cell<usize>,
    /// By where they begin in the file.
    streams: RefCell<HashMap<usize, Option<Rc<Vec<u8>>>>>,
    /// By the number of their object.
    pub(super) fonts: RefCell<HashMap<u32, Rc<Font>>>,
}

/// Where `what` is in the bytes from `from` on.
pub(super) fn find(bytes: &[u8], what: &[u8], from: usize) -> Option<usize> {
    let rest = bytes.get(from..)?;
    let mut at = 0;
    loop {
        at += rest[at..].iter().position(|c| *c == what[0])?;
        if rest[at..].starts_with(what) {
            return Some(from + at);
        }
        at += 1;
    }
}

fn rfind(bytes: &[u8], what: &[u8]) -> Option<usize> {
    let mut end = bytes.len();
    loop {
        end = bytes[..end].iter().rposition(|c| *c == what[0])?;
        if bytes[end..].starts_with(what) {
            return Some(end);
        }
    }
}

/// The number that ends right before `end`, after at least one space, and where it begins.
fn number_before(bytes: &[u8], end: usize) -> Option<(u32, usize)> {
    let blank = bytes[..end].iter().rev().take_while(|c| is_space(**c));
    let end = end - Some(blank.count()).filter(|n| *n > 0)?;
    let digits = bytes[..end].iter().rev().take(10);
    let begin = end - digits.take_while(|c| c.is_ascii_digit()).count();
    let number = std::str::from_utf8(&bytes[begin..end]).ok()?.parse().ok()?;
    Some((number, begin))
}

impl<'b> Document<'b> {
    pub(super) fn read(bytes: &'b [u8], end: Instant) -> Document<'b> {
        let mut document = Document {
            bytes,
            objects: HashMap::new(),
            values: 0,
            end,
            unpacked: Cell::new(0),
            streams: RefCell::default(),
            fonts: RefCell::default(),
        };
        document.scan();
        document
    }

    pub(super) fn is_empty(&self) -> bool {
        self.objects.is_empty()
    }

    /// Whether the time for the file is up.
    pub(super) fn late(&self) -> bool {
        Instant::now() > self.end
    }

    fn full(&self) -> bool {
        self.objects.len() >= OBJECTS || self.values >= VALUES || self.late()
    }

    /// Reads every `1 0 obj`; a later one replaces an earlier, as an update of a file does. Then the objects
    /// in object streams, where no plain object has the number.
    fn scan(&mut self) {
        let mut packed = Vec::new();
        let mut at = 0;
        while let Some(word) = find(self.bytes, b"obj", at) {
            at = word + 3;
            if self.full() {
                break;
            }
            let more = |c: &u8| c.is_ascii_alphanumeric() || *c == b'_';
            if self.bytes.get(at).is_some_and(more) {
                continue;
            }
            let number = number_before(self.bytes, word)
                .and_then(|(_, begin)| number_before(self.bytes, begin));
            let Some((number, _)) = number else { continue };
            let mut lexer = Lexer::new(self.bytes, at);
            let value = lexer.object(true);
            self.values += lexer.used();
            let Some(mut value) = value else { continue };
            let end = lexer.at;
            lexer.skip();
            let stream = lexer.rest().starts_with(b"stream");
            // One without its end may have swallowed the objects after it, which are looked for again.
            if stream || lexer.rest().starts_with(b"endobj") {
                at = end;
            }
            if let Value::Dict(dict) = value {
                value = if stream {
                    let mut start = lexer.at + 6;
                    for end in *b"\r\n" {
                        start += usize::from(self.bytes.get(start) == Some(&end));
                    }
                    if dict.get("Type").name() == Some("ObjStm") {
                        packed.push(number);
                    }
                    Value::Stream(dict, start)
                } else {
                    Value::Dict(dict)
                };
            }
            self.objects.insert(number, value);
        }
        for number in packed {
            if self.full() {
                break;
            }
            self.unpack(number);
        }
    }

    /// Reads the objects in an object stream.
    fn unpack(&mut self, number: u32) {
        let Some(Value::Stream(dict, _)) = self.objects.get(&number) else {
            return;
        };
        let count = self.number(dict.get("N")) as usize;
        let first = self.number(dict.get("First")) as usize;
        let Some(data) = self.data(&Value::Ref(number)) else {
            return;
        };
        let mut lexer = Lexer::new(&data, 0);
        let mut entries = Vec::new();
        for _ in 0..count.min(OBJECTS) {
            let (Some(Value::Num(number)), Some(Value::Num(at))) =
                (lexer.object(false), lexer.object(false))
            else {
                break;
            };
            entries.push((number as u32, at as usize));
        }
        for (number, at) in entries {
            if self.full() {
                return;
            }
            let at = first.saturating_add(at);
            if at >= data.len() || self.objects.contains_key(&number) {
                continue;
            }
            let mut lexer = Lexer::new(&data, at);
            let value = lexer.object(true);
            self.values += lexer.used();
            if let Some(value) = value {
                self.objects.insert(number, value);
            }
        }
    }

    /// Follows references, a few deep.
    pub(super) fn resolve<'v>(&'v self, mut value: &'v Value) -> &'v Value {
        for _ in 0..16 {
            match value {
                Value::Ref(number) => value = self.objects.get(number).unwrap_or(&Value::Null),
                _ => return value,
            }
        }
        &Value::Null
    }

    pub(super) fn dict<'v>(&'v self, value: &'v Value) -> Option<&'v Dict> {
        match self.resolve(value) {
            Value::Dict(dict) | Value::Stream(dict, _) => Some(dict),
            _ => None,
        }
    }

    /// The value of a key, resolved.
    pub(super) fn get<'v>(&'v self, dict: &'v Dict, key: &str) -> &'v Value {
        self.resolve(dict.get(key))
    }

    /// A number, 0 when it is none.
    pub(super) fn number(&self, value: &Value) -> f64 {
        match self.resolve(value) {
            Value::Num(number) => *number,
            _ => 0.0,
        }
    }

    /// Whether the last trailer, or the last cross-reference stream, names what encrypts the file.
    pub(super) fn encrypted(&self) -> bool {
        [&b"trailer"[..], b"/XRef"].iter().any(|begin| {
            let Some(at) = rfind(self.bytes, begin) else {
                return false;
            };
            let near = &self.bytes[at..self.bytes.len().min(at + 4096)];
            find(near, b"/Encrypt", 0).is_some_and(|at| {
                let mut lexer = Lexer::new(near, at + 8);
                lexer.skip();
                lexer
                    .peek()
                    .is_some_and(|c| c.is_ascii_digit() || c == b'<')
            })
        })
    }

    /// The newest catalog that the file names, or any.
    pub(super) fn root(&self) -> Option<&Dict> {
        let mut bytes = self.bytes;
        while let Some(at) = rfind(bytes, b"/Root") {
            if let Some(Value::Ref(number)) = Lexer::new(self.bytes, at + 5).object(true)
                && let Some(root) = self.objects.get(&number).and_then(|r| self.dict(r))
            {
                return Some(root);
            }
            bytes = &bytes[..at];
            if self.late() {
                break;
            }
        }
        let catalogs = self.objects.values().filter_map(|v| match v {
            Value::Dict(dict) if dict.get("Type").name() == Some("Catalog") => Some(dict),
            _ => None,
        });
        catalogs.into_iter().next()
    }

    /// A stream's bytes, unpacked; `None` for no stream, a packing that is not read, or too much.
    pub(super) fn data(&self, value: &Value) -> Option<Rc<Vec<u8>>> {
        let Value::Stream(dict, start) = self.resolve(value) else {
            return None;
        };
        if let Some(known) = self.streams.borrow().get(start) {
            return known.clone();
        }
        let data = self.unpacked(dict, *start).map(Rc::new);
        self.streams.borrow_mut().insert(*start, data.clone());
        data
    }

    fn unpacked(&self, dict: &Dict, start: usize) -> Option<Vec<u8>> {
        let filters = self.get(dict, "Filter");
        let parameters = self.get(dict, "DecodeParms");
        let filters = match filters {
            Value::Name(_) => std::slice::from_ref(filters),
            other => other.array(),
        };
        if filters.len() > FILTERS {
            return None;
        }
        let raw = self.raw(dict, start);
        let mut data: Option<Vec<u8>> = None;
        for (i, filter) in filters.iter().enumerate() {
            let own = match parameters {
                Value::Array(all) => all.get(i).unwrap_or(&Value::Null),
                one => one,
            };
            let room = STREAMS.checked_sub(self.unpacked.get())?.min(STREAM);
            let input = data.as_deref().unwrap_or(raw);
            let name = self.resolve(filter).name()?;
            let output = unpack(name, &self.predictor(own), input, room);
            // What was too much was work too.
            let used = output.as_ref().map_or(room / 8, Vec::len);
            self.unpacked.set(self.unpacked.get() + used);
            data = Some(output?);
        }
        Some(data.unwrap_or_else(|| raw[..raw.len().min(STREAM)].to_vec()))
    }

    fn predictor(&self, parameters: &Value) -> Predictor {
        let number = |key: &str, default: usize| {
            let dict = self.dict(parameters);
            match dict.map_or(0.0, |dict| self.number(dict.get(key))) {
                n if n >= 1.0 => n as usize,
                _ => default,
            }
        };
        Predictor {
            kind: number("Predictor", 1),
            columns: number("Columns", 1),
            colors: number("Colors", 1),
            bits: number("BitsPerComponent", 8),
        }
    }

    /// A stream's bytes as the file has them: by its length when that is right, else up to its end mark.
    fn raw(&self, dict: &Dict, start: usize) -> &'b [u8] {
        let rest = self.bytes.get(start..).unwrap_or_default();
        let length = self.number(dict.get("Length")) as usize;
        if length > 0 && length <= rest.len() {
            let mut after = Lexer::new(rest, length);
            while after.peek().is_some_and(is_space) {
                after.at += 1;
            }
            if after.rest().starts_with(b"endstream") {
                return &rest[..length];
            }
        }
        let end = find(rest, b"endstream", 0).unwrap_or(rest.len());
        let blank = rest[..end].iter().rev();
        let blank = blank.take_while(|c| matches!(c, b'\r' | b'\n')).count();
        &rest[..end - blank]
    }
}
