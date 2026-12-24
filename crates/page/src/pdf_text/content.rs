//! The text that a page's content shows, in the order it shows it.

use std::collections::HashMap;
use std::rc::Rc;

use super::document::{Document, find};
use super::font::{Font, GlyphText};
use super::lexer::{Dict, Lexer, Value, is_space};

const FORMS: usize = 8;
/// The operators of one page, its forms included.
const OPERATORS: usize = 2_000_000;

type Matrix = [f64; 6];

const IDENTITY: Matrix = [1.0, 0.0, 0.0, 1.0, 0.0, 0.0];

fn multiply(a: Matrix, b: Matrix) -> Matrix {
    [
        a[0] * b[0] + a[1] * b[2],
        a[0] * b[1] + a[1] * b[3],
        a[2] * b[0] + a[3] * b[2],
        a[2] * b[1] + a[3] * b[3],
        a[4] * b[0] + a[5] * b[2] + b[4],
        a[4] * b[1] + a[5] * b[3] + b[5],
    ]
}

fn moved(x: f64, y: f64, by: Matrix) -> Matrix {
    multiply([1.0, 0.0, 0.0, 1.0, x, y], by)
}

/// Puts what a page shows into lines: a new one where the pen moved up or down, a space where it jumped.
#[derive(Default)]
pub(super) struct Lines {
    out: String,
    /// Where the last text ended.
    end: Option<(f64, f64)>,
    /// Some of it was in a font whose codes could not be read.
    pub(super) unread: bool,
    room: usize,
    operators: usize,
}

impl Lines {
    pub(super) fn new(room: usize) -> Lines {
        Lines {
            room,
            ..Lines::default()
        }
    }

    fn show(&mut self, text: &str, (x, y): (f64, f64), end: f64, size: f64) {
        if text.is_empty() {
            return;
        }
        if self.out.len() + text.len() > self.room {
            self.unread = true;
            return;
        }
        if let Some((last, line)) = self.end {
            let spaced = self.out.ends_with(' ') || text.starts_with(' ');
            if (y - line).abs() > size.max(1.0) * 0.5 {
                self.out.push('\n');
            } else if x - last > size.max(1.0) * 0.2 && !spaced {
                self.out.push(' ');
            }
        }
        self.out.push_str(text);
        self.end = Some((end, y));
    }

    pub(super) fn text(&self) -> String {
        let mut text = String::with_capacity(self.out.len());
        for line in self.out.split('\n') {
            let line = crate::clean(line, line.len());
            if !line.is_empty() {
                if !text.is_empty() {
                    text.push('\n');
                }
                text.push_str(&line);
            }
        }
        text
    }
}

/// The state of a content's text, as far as its order needs it.
#[derive(Clone)]
struct Pen {
    text: Matrix,
    line: Matrix,
    page: Matrix,
    font: Option<Rc<Font>>,
    size: f64,
    letters: f64,
    words: f64,
    stretch: f64,
    leading: f64,
}

impl Pen {
    fn at(&self) -> (f64, f64) {
        let m = multiply(self.text, self.page);
        (m[4], m[5])
    }

    fn height(&self) -> f64 {
        let m = multiply(self.text, self.page);
        self.size * m[2].hypot(m[3])
    }

    fn new_line(&mut self, x: f64, y: f64) {
        self.line = moved(x, y, self.line);
        self.text = self.line;
    }

    fn show(&mut self, text: &[u8], lines: &mut Lines) {
        let font = self
            .font
            .get_or_insert_with(|| Rc::new(Font::plain()))
            .clone();
        let begin = self.at();
        let mut shown = String::new();
        for glyph in font.glyphs(text) {
            match glyph.text {
                GlyphText::Known(text) => shown.push_str(text),
                GlyphText::Letter(letter) => shown.push(letter),
                GlyphText::Silent => {}
                GlyphText::Unread => lines.unread = true,
            }
            let mut by = glyph.width / 1000.0 * self.size + self.letters;
            if glyph.space {
                by += self.words;
            }
            self.text = moved(by * self.stretch, 0.0, self.text);
        }
        lines.show(&shown, begin, self.at().0, self.height());
    }

    /// Shows texts with the pen moved between them.
    fn show_all(&mut self, parts: &[Value], lines: &mut Lines) {
        for part in parts {
            match part {
                Value::Text(text) => self.show(text, lines),
                Value::Num(back) => {
                    // A gap this wide is a space between words.
                    if *back < -200.0 {
                        let at = self.at();
                        lines.show(" ", at, at.0, self.height());
                    }
                    let by = -back / 1000.0 * self.size * self.stretch;
                    self.text = moved(by, 0.0, self.text);
                }
                _ => {}
            }
        }
    }
}

/// Reads one content with its resources, and the forms it draws.
pub(super) fn run(
    document: &Document<'_>,
    content: &[u8],
    resources: Option<&Dict>,
    lines: &mut Lines,
    depth: usize,
) {
    let of = |key: &str| resources.and_then(|r| document.dict(r.get(key)));
    let (fonts, forms) = (of("Font"), of("XObject"));
    let mut known: HashMap<String, Rc<Font>> = HashMap::new();
    let mut pen = Pen {
        text: IDENTITY,
        line: IDENTITY,
        page: IDENTITY,
        font: None,
        size: 1.0,
        letters: 0.0,
        words: 0.0,
        stretch: 1.0,
        leading: 0.0,
    };
    let mut kept: Vec<Matrix> = Vec::new();
    let mut lexer = Lexer::new(content, 0);
    let mut args: Vec<Value> = Vec::new();
    while let Some(value) = lexer.object(false) {
        let Value::Word(operator) = value else {
            if args.len() < 32 {
                args.push(value);
            }
            continue;
        };
        lines.operators += 1;
        if lines.operators > OPERATORS || (lines.operators.is_multiple_of(256) && document.late()) {
            lines.unread = true;
            return;
        }
        let n = |at: usize| match args.get(at) {
            Some(Value::Num(number)) => *number,
            _ => 0.0,
        };
        let matrix = || (args.len() == 6).then(|| [n(0), n(1), n(2), n(3), n(4), n(5)]);
        match operator.as_str() {
            "q" if kept.len() < 64 => kept.push(pen.page),
            "Q" => pen.page = kept.pop().unwrap_or(pen.page),
            "cm" => pen.page = matrix().map_or(pen.page, |m| multiply(m, pen.page)),
            "BT" => (pen.text, pen.line) = (IDENTITY, IDENTITY),
            "Tf" => {
                if let Some(name) = args.first().and_then(Value::name) {
                    let font = known.entry(name.to_string());
                    let font = font.or_insert_with(|| font_of(document, fonts, name));
                    (pen.font, pen.size) = (Some(font.clone()), n(1));
                }
            }
            "Tc" => pen.letters = n(0),
            "Tw" => pen.words = n(0),
            "Tz" => pen.stretch = n(0) / 100.0,
            "TL" => pen.leading = n(0),
            "Td" => pen.new_line(n(0), n(1)),
            "TD" => {
                pen.new_line(n(0), n(1));
                pen.leading = -n(1);
            }
            "Tm" => {
                if let Some(matrix) = matrix() {
                    (pen.line, pen.text) = (matrix, matrix);
                }
            }
            "T*" => pen.new_line(0.0, -pen.leading),
            "Tj" | "'" | "\"" => {
                if operator != "Tj" {
                    pen.new_line(0.0, -pen.leading);
                }
                if operator == "\"" && args.len() == 3 {
                    (pen.words, pen.letters) = (n(0), n(1));
                }
                if let Some(Value::Text(text)) = args.last() {
                    pen.show(text, lines);
                }
            }
            "TJ" => pen.show_all(args.first().map_or(&[], Value::array), lines),
            "Do" if depth < FORMS => {
                let name = args.first().and_then(Value::name);
                if let Some((forms, name)) = forms.zip(name) {
                    form(document, forms.get(name), resources, lines, depth);
                }
            }
            "BI" => {
                // The bytes of a picture in the content are no operators.
                let Some(data) = find(content, b"ID", lexer.at) else {
                    return;
                };
                let end = content[data..]
                    .windows(3)
                    .position(|w| is_space(w[0]) && &w[1..] == b"EI");
                let Some(end) = end else { return };
                lexer.at = data + end + 3;
            }
            _ => {}
        }
        args.clear();
    }
}

fn font_of(document: &Document<'_>, fonts: Option<&Dict>, name: &str) -> Rc<Font> {
    let font = fonts.map_or(&Value::Null, |fonts| fonts.get(name));
    let Value::Ref(number) = font else {
        return Rc::new(Font::of(document, font));
    };
    if let Some(font) = document.fonts.borrow().get(number) {
        return font.clone();
    }
    let read = Rc::new(Font::of(document, font));
    document.fonts.borrow_mut().insert(*number, read.clone());
    read
}

fn form(
    document: &Document<'_>,
    form: &Value,
    around: Option<&Dict>,
    lines: &mut Lines,
    depth: usize,
) {
    let Value::Stream(dict, _) = document.resolve(form) else {
        return;
    };
    if document.get(dict, "Subtype").name() != Some("Form") {
        return;
    }
    if let Some(content) = document.data(form) {
        let own = document.dict(dict.get("Resources"));
        run(document, &content, own.or(around), lines, depth + 1);
    }
}
