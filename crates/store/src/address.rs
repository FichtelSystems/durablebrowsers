//! What is kept of a page's address: never a login.

/// The address without the `user:password@` of its authority.
pub fn bare(address: &str) -> String {
    match authority(address) {
        Some((start, end)) => match address[start..end].rfind('@') {
            Some(at) => format!("{}{}", &address[..start], &address[start + at + 1..]),
            None => address.to_owned(),
        },
        None => address.to_owned(),
    }
}

/// Host and port of a web page's address, `None` for any other.
pub fn site(address: &str) -> Option<String> {
    let scheme = address.split_once("://")?.0;
    if !scheme.eq_ignore_ascii_case("http") && !scheme.eq_ignore_ascii_case("https") {
        return None;
    }
    let (start, end) = authority(address)?;
    let host = address[start..end].rsplit('@').next()?;
    (!host.is_empty()).then(|| host.to_ascii_lowercase())
}

fn authority(address: &str) -> Option<(usize, usize)> {
    let slashes = address.find("//")?;
    // Behind anything but a scheme the slashes belong to a path or to the text of a data: page.
    let scheme = &address[..slashes];
    if !scheme
        .chars()
        .all(|c| c.is_ascii_alphanumeric() || "+-.:".contains(c))
    {
        return None;
    }
    let start = slashes + 2;
    let end = address[start..]
        .find(['/', '\\', '?', '#'])
        .map_or(address.len(), |i| start + i);
    Some((start, end))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_login_goes_and_nothing_else() {
        for (sent, kept) in [
            (
                "https://a:b@git.example/x?y=c@d",
                "https://git.example/x?y=c@d",
            ),
            ("https://a:p@ss@git.example", "https://git.example"),
            ("https://git.example/@me", "https://git.example/@me"),
            (
                "data:text/html,<a href=//x@y>",
                "data:text/html,<a href=//x@y>",
            ),
            ("view-source:https://a:b@c/", "view-source:https://c/"),
            ("about:blank", "about:blank"),
        ] {
            assert_eq!(bare(sent), kept);
        }
    }

    #[test]
    fn only_a_web_page_has_a_site() {
        assert_eq!(
            site("https://u:p@Git.Example:8443/x").as_deref(),
            Some("git.example:8443")
        );
        assert_eq!(site("file:///tmp/x.html"), None);
        assert_eq!(site("about:blank"), None);
    }
}
