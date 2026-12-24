use crate::tree::{Forest, Node};

use super::furniture;

/// Beyond this many cells the short rows of a table are not filled up: a page could make a small table huge.
const FILLED: usize = 200_000;

/// What a node holds, as blocks of Markdown.
pub(super) fn blocks(forest: &Forest<'_>, at: u32) -> Vec<String> {
    let mut writer = Markdown {
        forest,
        out: Vec::new(),
    };
    writer.blocks(forest.kids(at));
    writer.out
}

/// What is for operating the page, not for reading it.
fn control(role: &str) -> bool {
    matches!(
        role,
        "button"
            | "textbox"
            | "searchbox"
            | "combobox"
            | "checkbox"
            | "radio"
            | "switch"
            | "slider"
            | "spinbutton"
            | "option"
            | "menuitem"
            | "tab"
            | "summary"
            | "TextField"
            | "PopUpButton"
            | "ListBox"
    )
}

fn squeeze(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for word in text.split_whitespace() {
        if !out.is_empty() {
            out.push(' ');
        }
        out.push_str(word);
    }
    out
}

fn wrap(run: &mut String, mark: &str, text: &str) {
    let text = text.trim();
    if !text.is_empty() {
        run.extend([mark, text, mark]);
    }
}

struct Markdown<'f, 'a> {
    forest: &'f Forest<'a>,
    out: Vec<String>,
}

impl<'f, 'a> Markdown<'f, 'a> {
    fn sub(&self, nodes: &[u32]) -> Vec<String> {
        let mut sub = Markdown {
            forest: self.forest,
            out: Vec::new(),
        };
        sub.blocks(nodes);
        sub.out
    }

    fn add(&mut self, block: String) {
        if !block.trim().is_empty() {
            self.out.push(block);
        }
    }

    fn blocks(&mut self, nodes: &[u32]) {
        let mut run = String::new();
        for at in nodes {
            self.block(*at, &mut run);
        }
        self.flush(&mut run);
    }

    fn flush(&mut self, run: &mut String) {
        self.add(squeeze(run));
        run.clear();
    }

    /// Writes a node as a block of its own, or into the running line when it is part of one.
    fn block(&mut self, at: u32, run: &mut String) {
        let forest = self.forest;
        let (node, kids) = (forest.node(at), forest.kids(at));
        let role = &*node.role;
        if self.in_line(at, run, false) {
            return;
        }
        self.flush(run);
        let block = match role {
            "heading" => {
                let level: usize = node.prop("level").parse().unwrap_or(1);
                format!("{} {}", "#".repeat(level.clamp(1, 6)), self.described(at))
            }
            "paragraph" => self.described(at),
            "list" => self.list(kids),
            "table" | "grid" | "treegrid" => self.table(at),
            "Pre" | "code" => fenced(self.raw(at).trim_matches('\n')),
            "blockquote" => quoted(&self.sub(kids).join("\n\n")),
            "separator" => "---".into(),
            "listitem" | "term" | "definition" | "caption" => self.text(kids),
            // A container, a section, a figure: a break around what it holds.
            _ => return self.blocks(kids),
        };
        self.add(block);
    }

    /// What nodes say in one line, with its inline Markdown.
    fn text(&self, nodes: &[u32]) -> String {
        let mut run = String::new();
        self.line(nodes, &mut run);
        squeeze(&run)
    }

    fn line(&self, nodes: &[u32], run: &mut String) {
        for at in nodes {
            if !self.in_line(*at, run, true) {
                // A block inside a line: its text, set off.
                run.push(' ');
                self.line(self.forest.kids(*at), run);
                run.push(' ');
            }
        }
    }

    /// Writes a node that is part of a line; false when it is a block.
    fn in_line(&self, at: u32, run: &mut String, inline: bool) -> bool {
        let node = self.forest.node(at);
        let kids = self.forest.kids(at);
        match &*node.role {
            "LineBreak" => run.push(' '),
            "ListMarker" => {}
            "StaticText" if node.ignored => {}
            "StaticText" => run.push_str(&node.name),
            "link" => run.push_str(&self.link(at, node)),
            "strong" => wrap(run, "**", &self.text(kids)),
            "emphasis" => wrap(run, "*", &self.text(kids)),
            "code" => {
                let raw = self.raw(at);
                if !inline && raw.contains('\n') {
                    return false;
                }
                wrap(run, "`", &raw);
            }
            "image" => {
                let name = squeeze(&node.name);
                if !name.is_empty() {
                    run.extend(["[image: ", &name, "]"]);
                }
            }
            role => return furniture(role) || control(role),
        }
        true
    }

    /// The text under a node as it is, with its line breaks: for code.
    fn raw(&self, at: u32) -> String {
        fn walk(forest: &Forest<'_>, at: u32, out: &mut String) {
            let node = forest.node(at);
            match &*node.role {
                "StaticText" if node.ignored => {}
                "StaticText" => out.push_str(&node.name),
                "LineBreak" => out.push('\n'),
                "ListMarker" => {}
                _ => {
                    for kid in forest.kids(at) {
                        walk(forest, *kid, out);
                    }
                }
            }
        }
        let mut out = String::new();
        walk(self.forest, at, &mut out);
        out
    }

    /// What a node holds as a line, or its name when it holds no text.
    fn described(&self, at: u32) -> String {
        let text = self.text(self.forest.kids(at));
        if text.is_empty() {
            squeeze(&self.forest.node(at).name)
        } else {
            text
        }
    }

    fn link(&self, at: u32, node: &Node<'_>) -> String {
        let label = self.described(at);
        let url = node.prop("url").trim();
        let scheme = |s: &str| {
            url.get(..s.len())
                .is_some_and(|begin| begin.eq_ignore_ascii_case(s))
        };
        if label.is_empty() || url.is_empty() || scheme("javascript:") || scheme("data:") {
            return label;
        }
        let label = label.replace('[', "\\[").replace(']', "\\]");
        let mut address = String::with_capacity(url.len());
        for c in url.chars() {
            match c {
                '(' => address.push_str("%28"),
                ')' => address.push_str("%29"),
                c if c.is_whitespace() => address.push_str("%20"),
                c => address.push(c),
            }
        }
        format!("[{label}]({address})")
    }

    /// A list, its items numbered when the browser's markers are numbers.
    fn list(&self, kids: &[u32]) -> String {
        let forest = self.forest;
        let items: Vec<u32> = kids
            .iter()
            .copied()
            .filter(|kid| forest.node(*kid).role == "listitem")
            .collect();
        let markers = items.first().map_or(&[][..], |first| forest.kids(*first));
        let mut number: Option<u64> = markers
            .iter()
            .map(|kid| forest.node(*kid))
            .filter(|node| node.role == "ListMarker")
            .find_map(|node| node.name.trim().trim_end_matches(['.', ')']).parse().ok());
        let mut lines: Vec<String> = Vec::new();
        for item in items {
            let mark = match &mut number {
                Some(n) => {
                    let mark = format!("{n}. ");
                    *n = n.saturating_add(1);
                    mark
                }
                None => "- ".into(),
            };
            let pad = " ".repeat(mark.len());
            let below = format!("\n{pad}");
            for (i, block) in self.sub(forest.kids(item)).iter().enumerate() {
                let begin = if i == 0 { &mark } else { &pad };
                lines.push(format!("{begin}{}", block.replace('\n', &below)));
            }
        }
        lines.join("\n")
    }

    /// A table, its first row the header.
    fn table(&self, at: u32) -> String {
        let mut rows = Vec::new();
        self.table_rows(at, &mut rows);
        let width = rows.iter().map(Vec::len).max().unwrap_or(0);
        if width == 0 {
            return String::new();
        }
        let fill = width * rows.len() <= FILLED;
        let mut out = String::new();
        for (i, mut row) in rows.into_iter().enumerate() {
            if fill || i == 0 {
                row.resize(width, String::new());
            }
            if i > 0 {
                out.push('\n');
            }
            out.extend(["| ", &row.join(" | "), " |"]);
            if i == 0 {
                out.push_str("\n|");
                out.push_str(&" --- |".repeat(width));
            }
        }
        out
    }

    fn table_rows(&self, at: u32, rows: &mut Vec<Vec<String>>) {
        for kid in self.forest.kids(at) {
            match &*self.forest.node(*kid).role {
                "row" => {
                    let cells = self.forest.kids(*kid).iter().filter(|cell| {
                        matches!(
                            &*self.forest.node(**cell).role,
                            "cell" | "gridcell" | "columnheader" | "rowheader"
                        )
                    });
                    rows.push(
                        cells
                            .map(|cell| self.described(*cell).replace('|', "\\|"))
                            .collect(),
                    );
                }
                "caption" | "Figcaption" => {}
                _ => self.table_rows(*kid, rows),
            }
        }
    }
}

/// A block of code whose fence is longer than any run of backquotes in it, so that code in a page cannot
/// close it and write Markdown of its own after it.
fn fenced(code: &str) -> String {
    let (mut longest, mut run) = (0, 0);
    for c in code.chars() {
        run = if c == '`' { run + 1 } else { 0 };
        longest = longest.max(run);
    }
    let fence = "`".repeat(3.max(longest + 1));
    format!("{fence}\n{code}\n{fence}")
}

fn quoted(text: &str) -> String {
    let lines = text.split('\n');
    let lines: Vec<String> = lines
        .map(|line| format!("> {line}").trim_end().to_string())
        .collect();
    lines.join("\n")
}
