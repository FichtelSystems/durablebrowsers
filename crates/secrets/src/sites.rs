//! Where a secret may go: host patterns, and the origin of a field's frame held against them. Hosts are
//! read by the parser of the URL standard, as the browser reads them.

use std::fmt;

use url::{Host, Url};

use crate::{Error, Result};

const MOST: usize = 20;
const LONGEST: usize = 260;

/// `example.com`, `*.example.com`, each with or without a port. Without one it stands for every port; a name
/// of this computer has one.
struct Site {
    host: Host,
    below: bool,
    port: Option<u16>,
}

impl Site {
    fn read(text: &str) -> std::result::Result<Site, &'static str> {
        let text = text.trim();
        if text.is_empty() || text.len() > LONGEST {
            return Err("it is empty or longer than 260 characters");
        }
        if text.contains(['/', '\\', '@', '?', '#', '%']) {
            return Err(
                "it is a host alone, such as example.com, without https://, a path or a user",
            );
        }
        let (below, rest) = match text.strip_prefix("*.") {
            Some(rest) => (true, rest),
            None => (false, text),
        };
        // An IPv6 address holds colons of its own.
        let end = if rest.starts_with('[') {
            rest.find(']')
                .ok_or("an IPv6 address needs its closing bracket")?
                + 1
        } else {
            rest.find(':').unwrap_or(rest.len())
        };
        let (host, port) = rest.split_at(end);
        let port = match port {
            "" => None,
            port => Some(read_port(port)?),
        };
        if host.contains('*') {
            return Err("a \"*\" stands only as \"*.\" in front of a name");
        }
        let host = Host::parse(host).map_err(|_| "it is not a host name or an IP address")?;
        let host = plain(host);
        match &host {
            Host::Domain(name) if !is_name(name) => {
                Err("a host name has dotted parts of 1 to 63 letters, digits and dashes")
            }
            Host::Ipv4(_) | Host::Ipv6(_) if below => {
                Err("\"*.\" stands in front of a name, not of an IP address")
            }
            // Every program of this computer can listen on one.
            host if port.is_none() && is_this_computer(host) => {
                Err("a site of this computer needs its port, such as localhost:5173")
            }
            _ => Ok(Site { host, below, port }),
        }
    }

    fn covers(&self, host: &Host, port: u16) -> bool {
        if self.port.is_some_and(|p| p != port) {
            return false;
        }
        match (&self.host, host) {
            (Host::Domain(name), Host::Domain(host)) if self.below => host
                .strip_suffix(name.as_str())
                .and_then(|above| above.strip_suffix('.'))
                .is_some_and(|above| !above.is_empty()),
            (mine, host) => mine == host,
        }
    }
}

impl fmt::Display for Site {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result {
        let below = if self.below { "*." } else { "" };
        write!(f, "{below}{}", self.host)?;
        self.port.map_or(Ok(()), |port| write!(f, ":{port}"))
    }
}

fn read_port(text: &str) -> std::result::Result<u16, &'static str> {
    let port = text
        .strip_prefix(':')
        .ok_or("only a port may follow an IPv6 address")?;
    if port.contains(':') {
        return Err("an IPv6 address is written in brackets");
    }
    match port.parse::<u16>() {
        Ok(n) if n != 0 && n.to_string() == port => Ok(n),
        _ => Err("a port is one number from 1 to 65535"),
    }
}

/// `example.com.` is the same host as `example.com`.
fn plain(host: Host) -> Host {
    match host {
        Host::Domain(mut name) => {
            if name.ends_with('.') {
                name.pop();
            }
            Host::Domain(name)
        }
        address => address,
    }
}

fn is_name(name: &str) -> bool {
    name.split('.').all(|part| {
        (1..=63).contains(&part.len())
            && part
                .bytes()
                .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-' || b == b'_')
    })
}

/// The sites in their normal form, each once.
pub(crate) fn read_all(sites: &[String]) -> Result<Vec<String>> {
    if sites.is_empty() || sites.len() > MOST {
        return Err(Error::Sites);
    }
    let mut all = Vec::new();
    for (i, text) in sites.iter().enumerate() {
        let site = Site::read(text).map_err(|why| Error::Site { n: i + 1, why })?;
        let site = site.to_string();
        if !all.contains(&site) {
            all.push(site);
        }
    }
    Ok(all)
}

/// Refuses an origin that is not one of the secret's sites.
pub(crate) fn permit(name: &str, sites: &[String], origin: &str) -> Result<()> {
    let url = Url::parse(origin).map_err(|_| Error::NoOrigin)?;
    let bare = url.username().is_empty()
        && url.password().is_none()
        && matches!(url.path(), "" | "/")
        && url.query().is_none()
        && url.fragment().is_none();
    let (true, Some(host), Some(port)) = (bare, url.host(), url.port_or_known_default()) else {
        return Err(Error::NoOrigin);
    };
    let host = plain(host.to_owned());
    match url.scheme() {
        "https" => {}
        "http" if is_this_computer(&host) => {}
        "http" => return Err(Error::Insecure),
        _ => return Err(Error::NoOrigin),
    }
    let mine = |text: &String| Site::read(text).is_ok_and(|site| site.covers(&host, port));
    if sites.iter().any(mine) {
        return Ok(());
    }
    Err(Error::Elsewhere {
        name: name.to_owned(),
        sites: sites.to_vec(),
    })
}

fn is_this_computer(host: &Host) -> bool {
    match host {
        Host::Domain(name) => name == "localhost" || name.ends_with(".localhost"),
        Host::Ipv4(address) => address.is_loopback(),
        Host::Ipv6(address) => address.is_loopback(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn permits(site: &str, origin: &str) -> bool {
        permit("shop", &read_all(&[site.into()]).unwrap(), origin).is_ok()
    }

    #[test]
    fn a_site_covers_its_own_hosts_alone() {
        for (site, origins) in [
            (
                "example.com",
                &[
                    ("https://example.com", true),
                    ("https://EXAMPLE.com", true),
                    ("https://example.com.", true),
                    ("https://example.com:443", true),
                    ("https://example.com:8443", true),
                    ("https://example.com..", false),
                    ("https://www.example.com", false),
                    ("https://evilexample.com", false),
                    ("https://example.com.evil.test", false),
                    ("https://example.co", false),
                    ("https://example.com%2eevil.test", false),
                    ("http://example.com", false),
                ][..],
            ),
            (
                "*.example.com",
                &[
                    ("https://www.example.com", true),
                    ("https://a.b.example.com", true),
                    ("https://www.Example.com.", true),
                    ("https://example.com", false),
                    ("https://.example.com", false),
                    ("https://evilexample.com", false),
                    ("https://www.example.com.evil.test", false),
                ],
            ),
            (
                "example.com:8443",
                &[
                    ("https://example.com:8443", true),
                    ("https://example.com", false),
                    ("https://example.com:84430", false),
                ],
            ),
            (
                "*.example.com:443",
                &[
                    ("https://a.example.com", true),
                    ("https://a.example.com:8443", false),
                ],
            ),
            (
                "10.1.2.3",
                &[
                    ("https://10.1.2.3", true),
                    ("https://10.1.2.30", false),
                    ("https://110.1.2.3", false),
                    ("https://10.1.2.3.evil.test", false),
                    ("http://10.1.2.3", false),
                ],
            ),
            (
                "[2001:db8::1]:443",
                &[
                    ("https://[2001:db8::1]", true),
                    ("https://[2001:0db8:0:0:0:0:0:1]:443", true),
                    ("https://[2001:db8::1]:80", false),
                    ("https://[2001:db8::2]", false),
                ],
            ),
        ] {
            for (origin, wanted) in origins {
                assert_eq!(permits(site, origin), *wanted, "{site} and {origin}");
            }
        }
    }

    #[test]
    fn a_name_in_other_letters_is_its_punycode() {
        for site in ["bücher.example", "BÜCHER.example", "xn--bcher-kva.example"] {
            assert_eq!(
                read_all(&[site.into()]).unwrap(),
                ["xn--bcher-kva.example"],
                "{site}"
            );
            assert!(permits(site, "https://xn--bcher-kva.example"));
            assert!(permits(site, "https://bücher.example"));
            assert!(!permits(site, "https://bucher.example"));
        }
        // The first letter is Cyrillic.
        assert!(!permits("example.com", "https://еxample.com"));
        assert!(permits(
            "*.bücher.example",
            "https://a.xn--bcher-kva.example"
        ));
    }

    #[test]
    fn only_this_computer_is_reached_over_http() {
        for (site, origin, wanted) in [
            ("localhost:5173", "http://localhost:5173", true),
            ("localhost:80", "http://LOCALHOST.", true),
            ("*.localhost:3000", "http://app.localhost:3000", true),
            ("127.0.0.1:8080", "http://127.0.0.1:8080", true),
            ("127.8.9.1:80", "http://127.8.9.1", true),
            ("[::1]:80", "http://[::1]", true),
            ("localhost:80", "http://localhost", true),
            ("localhost:443", "https://localhost", true),
            ("localhost:5173", "http://localhost:5174", false),
            ("localhost:80", "http://127.0.0.1", false),
            ("127.0.0.1:80", "http://localhost", false),
            ("*.localhost:80", "http://localhost", false),
            ("127.0.0.1:443", "https://127.0.0.1.nip.io", false),
        ] {
            assert_eq!(permits(site, origin), wanted, "{site} and {origin}");
        }
        // Without a port it would be every program that listens here, also when it is stored already.
        for site in [
            "localhost",
            "LOCALHOST.",
            "*.localhost",
            "app.localhost",
            "127.0.0.1",
            "127.9.9.9",
            "[::1]",
        ] {
            let error = read_all(&[site.into()]).unwrap_err();
            assert!(error.to_string().contains("needs its port"), "{site}");
            let given = permit("shop", &[site.into()], "http://localhost:5173");
            assert!(given.is_err(), "{site}");
        }
        for (site, origin) in [
            ("localhost.evil.test", "http://localhost.evil.test"),
            ("evillocalhost", "http://evillocalhost"),
            ("127.0.0.1.nip.io", "http://127.0.0.1.nip.io"),
            ("128.0.0.1", "http://128.0.0.1"),
            ("[::ffff:127.0.0.1]", "http://[::ffff:127.0.0.1]"),
        ] {
            let refused = permit("shop", &read_all(&[site.into()]).unwrap(), origin);
            assert_eq!(refused, Err(Error::Insecure), "{origin}");
        }
    }

    #[test]
    fn what_is_no_web_origin_gets_nothing() {
        let sites = ["shop.example".to_owned(), "*.shop.example".to_owned()];
        for origin in [
            "",
            "null",
            "://",
            "shop.example",
            "//shop.example",
            "data:text/html,<input>",
            "file:///C:/shop.example",
            "file://shop.example",
            "blob:https://shop.example/1",
            "filesystem:https://shop.example/x",
            "about:blank",
            "ftp://shop.example",
            "wss://shop.example",
            "chrome-extension://shop.example",
            "javascript:alert(1)//shop.example",
            "https://",
            "https://shop.example:99999",
            "https://user:pw@shop.example",
            "https://shop.example@evil.test",
            "https://shop.example\\@evil.test",
            "https://shop.example/login",
            "https://shop.example?a",
            "https://shop.example#a",
        ] {
            assert_eq!(
                permit("shop", &sites, origin),
                Err(Error::NoOrigin),
                "{origin}"
            );
        }
        assert!(permit("shop", &[], "https://shop.example").is_err());
        assert!(permit("shop", &["*".into()], "https://shop.example").is_err());
    }

    #[test]
    fn a_wrong_site_is_refused_and_not_repeated() {
        let long = [
            format!("{}.com", "a".repeat(64)),
            format!("{}com", "a.".repeat(140)),
        ];
        let wrong = [
            " ",
            "https://example.com",
            "example.com/path",
            "example.com/",
            "user@example.com",
            "ex%61mple.com",
            "*",
            "*.",
            "**.example.com",
            "*example.com",
            "ex*mple.com",
            "www.*.com",
            "*.*.example.com",
            "example.com:",
            "example.com:0",
            "example.com:65536",
            "example.com:http",
            "example.com:080",
            "example.com:+80",
            "example.com:8080:1",
            "localhost:4300-4399",
            "::1",
            "[::1",
            "[::1]x",
            "[::1]:",
            "[example.com]",
            "[127.0.0.1]",
            "*.10.0.0.1",
            "*.[::1]",
            "a..b",
            ".example.com",
            "example.com..",
            "exa mple.com",
            "(a|b).com",
            "(a).com",
            "^example.com$",
            "300.1.1.1",
        ];
        for text in wrong.into_iter().chain(long.iter().map(String::as_str)) {
            let sites = ["ok.example".to_owned(), text.to_owned()];
            let error = read_all(&sites).expect_err(text);
            assert!(matches!(error, Error::Site { n: 2, .. }), "{text}");
            assert!(text.len() < 6 || !error.to_string().contains(text));
        }
        assert_eq!(read_all(&[]), Err(Error::Sites));
        assert!(read_all(&[String::new()]).is_err());
        let many = |n| (0..n).map(|i| format!("h{i}.example")).collect::<Vec<_>>();
        assert_eq!(read_all(&many(21)), Err(Error::Sites));
        assert_eq!(read_all(&many(20)).unwrap().len(), 20);
    }

    #[test]
    fn sites_are_kept_in_one_form() {
        let sites = [
            "Shop.Example",
            " shop.example. ",
            "*.shop.example:8443",
            "[0::1]:3000",
        ];
        assert_eq!(
            read_all(&sites.map(String::from)).unwrap(),
            ["shop.example", "*.shop.example:8443", "[::1]:3000"]
        );
    }
}
