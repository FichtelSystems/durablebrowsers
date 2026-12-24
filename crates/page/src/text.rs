use std::borrow::Cow;

/// A page's text without the characters that nobody sees but that act: control characters, and those that
/// turn the direction of what follows them.
pub(crate) fn plain(text: &str) -> Cow<'_, str> {
    let acts = |c: char| {
        matches!(c, '\u{202a}'..='\u{202e}' | '\u{2066}'..='\u{2069}')
            || (c.is_control() && !c.is_whitespace())
    };
    if text.contains(acts) {
        Cow::Owned(text.chars().filter(|c| !acts(*c)).collect())
    } else {
        Cow::Borrowed(text)
    }
}

/// A page's text for an answer: on one line, single spaces, at most `max` characters.
pub fn clean(text: &str, max: usize) -> String {
    let text = plain(text);
    let mut out = String::with_capacity(text.len().min(max * 4));
    let mut count = 0;
    for word in text.split_whitespace() {
        let space = usize::from(!out.is_empty());
        let chars = word.chars().count();
        if count + space + chars > max {
            let left = max.saturating_sub(count + space);
            if left > 0 {
                out.extend(std::iter::repeat_n(' ', space));
                out.extend(word.chars().take(left));
            }
            out.push('…');
            return out;
        }
        out.extend(std::iter::repeat_n(' ', space));
        out.push_str(word);
        count += space + chars;
    }
    out
}

/// An address without its `user:password@`.
pub fn bare(address: &str) -> String {
    let Some((scheme, rest)) = address.split_once("//") else {
        return address.to_string();
    };
    // `data:` and `javascript:` have no login, and their text may hold anything.
    if !scheme.ends_with(':') || scheme[..scheme.len() - 1].contains([':', '/', '?', '#', ',']) {
        return address.to_string();
    }
    let host_end = rest.find(['/', '?', '#', '\\']).unwrap_or(rest.len());
    match rest[..host_end].rfind('@') {
        Some(at) => format!("{scheme}//{}", &rest[at + 1..]),
        None => address.to_string(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn text_is_on_one_line_and_cut() {
        assert_eq!(clean("  a \n\t b  ", 10), "a b");
        assert_eq!(clean("Sign in", 7), "Sign in");
        assert_eq!(clean("Sign in now", 7), "Sign in…");
        assert_eq!(clean("Straße über", 4), "Stra…");
        assert_eq!(clean("a b", 1), "a…");
        assert_eq!(clean("", 5), "");
        assert_eq!(clean("a\u{202e}b\u{7}\u{2066} c\u{0}", 9), "ab c");
    }

    #[test]
    fn a_login_in_an_address_is_taken_out() {
        for (with, without) in [
            (
                "https://ada:se@cret@git.example/a?b=c@d",
                "https://git.example/a?b=c@d",
            ),
            ("http://user@localhost:3000", "http://localhost:3000"),
            ("https://git.example/@ada", "https://git.example/@ada"),
            ("https://git.example?q=a@b", "https://git.example?q=a@b"),
            ("about:blank", "about:blank"),
            (
                "data:text/html,<a href=//x@y>",
                "data:text/html,<a href=//x@y>",
            ),
        ] {
            assert_eq!(bare(with), without);
        }
    }
}
