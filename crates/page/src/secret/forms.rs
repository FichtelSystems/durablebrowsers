//! The ways a value may come back in a text.

use std::collections::HashSet;

use base64::Engine;
use base64::engine::general_purpose::{STANDARD_NO_PAD, URL_SAFE_NO_PAD};

/// One spelling of a value.
pub(super) struct Form {
    pub(super) text: String,
    /// So short that it is masked only where it stands alone: "abc" is a part of too many words.
    pub(super) alone: bool,
    pub(super) of: Of,
}

/// Whose text it is, the one that is guarded most last.
#[derive(Clone, Copy, Debug, PartialEq, Eq, PartialOrd, Ord)]
pub(super) enum Of {
    /// A password that the agent typed.
    Typed,
    /// A stored text that may be read on the screen, as a user name.
    Name,
    /// A stored password, or a one-time code.
    Secret,
}

/// Every form of a value, itself first: escaped for an address, a form, HTML and JSON, for two of these at
/// once as they are met, and in base64, also inside a longer text that was encoded whole.
pub(super) fn forms(value: &str, of: Of) -> Vec<Form> {
    // One character alone is every digit of a page whose code is typed box by box.
    let alone = match value.chars().count() {
        0 | 1 => return vec![],
        2 | 3 => true,
        _ => false,
    };
    let mut texts = vec![value.to_string()];
    let percent = once(percent_forms(value));
    // An address in the query of another one.
    for form in &percent {
        texts.push(form.replace('%', "%25"));
        texts.extend(percent_forms(form).into_iter().take(PLAIN_QUERY));
    }
    texts.extend(percent);
    texts.extend(html_forms(value));
    let json = once(json_forms(value));
    for form in &json {
        // JSON in a string of JSON, as an API's answer in a script's, and in an address.
        texts.extend(json_forms(form));
        texts.extend(percent_forms(form));
    }
    texts.extend(json);
    if !alone {
        texts.extend(base64_cores(value.as_bytes()));
    }
    let form = |text| Form { text, alone, of };
    once(texts).into_iter().map(form).collect()
}

fn once(mut texts: Vec<String>) -> Vec<String> {
    let mut seen = HashSet::new();
    texts.retain(|text| seen.insert(text.clone()));
    texts
}

/// How many of the first of [`percent_forms`] escape everything that has a meaning in an address.
const PLAIN_QUERY: usize = 8;

fn percent_forms(value: &str) -> Vec<String> {
    // What stays as it is: `encodeURIComponent`, RFC 3986, a sent form, `encodeURI`, and an address's query,
    // path and login as a browser writes them.
    let keeps: [(&str, bool); 8] = [
        ("-_.!~*'()", false),
        ("-_.~", false),
        ("*-._", true),
        ("-_.~", true),
        ("-_.!~*'();/?:@&=+$,#", false),
        ("-_.!~*();/?:@&=+$,%[]{}|\\^`", false),
        ("-_.!~*'();/:@&=+$,%[]|\\", false),
        ("-_.!~*'()&$,%+", false),
    ];
    let mut forms = vec![];
    for (keep, plus) in keeps {
        for digits in [b"0123456789ABCDEF", b"0123456789abcdef"] {
            let mut out = String::new();
            for byte in value.bytes() {
                if byte.is_ascii_alphanumeric() || keep.as_bytes().contains(&byte) {
                    out.push(byte as char);
                } else if byte == b' ' && plus {
                    out.push('+');
                } else {
                    out.push('%');
                    out.push(digits[usize::from(byte >> 4)] as char);
                    out.push(digits[usize::from(byte & 15)] as char);
                }
            }
            forms.push(out);
        }
    }
    forms
}

fn html_forms(value: &str) -> Vec<String> {
    // The text of an element, an attribute, and the escapes of the usual libraries.
    let kinds: [&[(char, &str)]; 5] = [
        &[('<', "&lt;"), ('>', "&gt;")],
        &[('"', "&quot;")],
        &[('<', "&lt;"), ('>', "&gt;"), ('"', "&quot;")],
        &[
            ('<', "&lt;"),
            ('>', "&gt;"),
            ('"', "&quot;"),
            ('\'', "&#39;"),
        ],
        &[
            ('<', "&lt;"),
            ('>', "&gt;"),
            ('"', "&#34;"),
            ('\'', "&#39;"),
        ],
    ];
    let mut forms: Vec<String> = kinds
        .iter()
        .map(|kind| {
            value
                .chars()
                .map(|c| match kind.iter().find(|(from, _)| *from == c) {
                    Some((_, to)) => (*to).to_string(),
                    None if c == '&' => "&amp;".into(),
                    None => c.to_string(),
                })
                .collect()
        })
        .collect();
    forms.push(forms[3].replace("&#39;", "&#x27;"));
    // Libraries that escape for an attribute without quotes too.
    for quote in ["&#39;", "&#x27;"] {
        let plain = forms[3].replace("&#39;", quote);
        let slash = plain.replace('/', "&#x2F;");
        let both = slash.replace('=', "&#x3D;");
        forms.push(plain.replace('=', "&#x3D;"));
        forms.push(both.replace('`', "&#x60;"));
        forms.extend([both, slash]);
    }
    forms
}

fn json_forms(value: &str) -> Vec<String> {
    let quoted = serde_json::Value::from(value).to_string();
    let plain = &quoted[1..quoted.len() - 1];
    let escaped = |also: fn(char) -> bool, upper: bool| -> String {
        let mut out = String::new();
        for c in plain.chars() {
            if !also(c) {
                out.push(c);
                continue;
            }
            for unit in c.encode_utf16(&mut [0; 2]) {
                out.push_str(&if upper {
                    format!("\\u{unit:04X}")
                } else {
                    format!("\\u{unit:04x}")
                });
            }
        }
        out
    };
    let mut forms = vec![
        plain.to_string(),
        escaped(|c| !c.is_ascii(), false),
        escaped(|c| !c.is_ascii(), true),
        escaped(|c| matches!(c, '<' | '>' | '&'), false),
        escaped(
            |c| !c.is_ascii() || matches!(c, '<' | '>' | '&' | '\'' | '+'),
            false,
        ),
        escaped(
            |c| !c.is_ascii() || matches!(c, '<' | '>' | '&' | '\'' | '+'),
            true,
        ),
    ];
    let slashes: Vec<String> = forms.iter().map(|f| f.replace('/', "\\/")).collect();
    forms.extend(slashes);
    forms
}

/// The characters of base64 that a value alone decides, for each of the three places it can begin at: what
/// stands before and after it in the encoded text changes the others.
fn base64_cores(value: &[u8]) -> Vec<String> {
    let mut cores = vec![];
    for before in 0..3 {
        let mut whole = vec![0; before];
        whole.extend_from_slice(value);
        let first = (before * 8).div_ceil(6);
        let last = whole.len() * 8 / 6;
        for core in [
            &STANDARD_NO_PAD.encode(&whole)[first..last],
            &URL_SAFE_NO_PAD.encode(&whole)[first..last],
        ] {
            cores.push(core.to_string());
        }
    }
    cores
}
