//! Which addresses are open, told from the address alone.

use std::net::{IpAddr, Ipv6Addr, SocketAddr};

use serde_json::{Value, json};
use url::{Host, Url};

/// What no page may open.
#[derive(Clone, Debug)]
pub struct Rules {
    /// Where the daemon listens.
    pub daemon: SocketAddr,
    /// Each with its subdomains, as the settings file has them: `ads.example`, `10.0.0.7`, `ads.example:8080`.
    pub blocked_hosts: Vec<String>,
}

const NAME_ON_OUR_PORT: &str = "a name on durablebrowsers' own port may lead to durablebrowsers itself, \
     which no page may open: use the server's IP address, or another port";

impl Rules {
    /// The value of Chrome's `--host-resolver-rules` that closes the same addresses to what a [`Guard`]
    /// cannot see: WebSocket, WebTransport and speculative loads. It holds as long as that Chrome runs.
    ///
    /// [`Guard`]: super::Guard
    pub fn resolver(&self) -> String {
        let port = self.daemon.port();
        let mut names = vec![];
        for own in [
            "localhost",
            "localhost.",
            "*.localhost",
            "*.localhost.",
            "127.*",
            "0.0.0.0",
            "[::1]",
            "[::]",
            "[::ffff:7f*",
            "[::ffff:0:0]",
        ] {
            names.push(format!("{own}:{port}"));
        }
        let ip = self.daemon.ip();
        if !ip.is_loopback() && !ip.is_unspecified() {
            names.push(self.daemon.to_string());
        }
        for blocked in Closed::new(self).blocked {
            let port = blocked.port.map(|p| format!(":{p}")).unwrap_or_default();
            match &blocked.host {
                Host::Domain(name) => {
                    for name in [name.clone(), format!("{name}.")] {
                        names.push(format!("{name}{port}"));
                        names.push(format!("*.{name}{port}"));
                    }
                }
                Host::Ipv4(ip) => {
                    names.push(format!("{ip}{port}"));
                    names.push(ipv6(ip.to_ipv6_mapped(), &port));
                }
                Host::Ipv6(ip) => names.push(ipv6(*ip, &port)),
            }
        }
        let rules: Vec<String> = names
            .iter()
            .map(|name| format!("MAP {name} ~NOTFOUND"))
            .collect();
        rules.join(", ")
    }
}

/// Chrome holds a rule without a port against the bare address, and one with a port against `[address]:port`.
fn ipv6(ip: Ipv6Addr, port: &str) -> String {
    let host = Host::<&str>::Ipv6(ip).to_string();
    if port.is_empty() {
        host.trim_matches(['[', ']']).to_string()
    } else {
        host + port
    }
}

/// What the rule says of an address before anything else is asked.
#[derive(Debug, PartialEq)]
pub(super) enum Look {
    Open,
    /// A file: its path decides.
    File,
    Refused(String),
}

/// The rules, read.
pub(super) struct Closed {
    daemon: SocketAddr,
    blocked: Vec<Blocked>,
}

struct Blocked {
    host: Host<String>,
    port: Option<u16>,
}

impl Blocked {
    fn read(entry: &str) -> Option<Blocked> {
        let entry = entry.trim();
        if let Ok(ip) = entry.parse::<Ipv6Addr>() {
            return Some(Blocked {
                host: plain(Host::Ipv6(ip)),
                port: None,
            });
        }
        let entry = entry.strip_prefix("*.").unwrap_or(entry);
        let url = Url::parse(&format!("http://{entry}")).ok()?;
        // Anything but a host and a port is no host: an address, a login, a pattern.
        let more = url.path() != "/"
            || url.query().is_some()
            || url.fragment().is_some()
            || !url.username().is_empty()
            || url.password().is_some()
            || entry.contains(['*', '/', '\\', '@', ' ', ',']);
        if more {
            return None;
        }
        Some(Blocked {
            host: plain(url.host()?.to_owned()),
            port: url.port(),
        })
    }

    fn holds(&self, host: &Host<String>, port: Option<u16>) -> bool {
        if self.port.is_some() && self.port != port {
            return false;
        }
        match (&self.host, host) {
            (Host::Domain(blocked), Host::Domain(asked)) => {
                asked == blocked
                    || asked
                        .strip_suffix(blocked.as_str())
                        .is_some_and(|front| front.ends_with('.'))
            }
            (blocked, asked) => blocked == asked,
        }
    }
}

/// One spelling for one host: no dot at the end, an IPv4 address inside IPv6 as itself.
fn plain(host: Host<String>) -> Host<String> {
    match host {
        Host::Domain(name) => Host::Domain(name.trim_end_matches('.').to_string()),
        Host::Ipv6(ip) => match ip.to_ipv4_mapped() {
            Some(ip) => Host::Ipv4(ip),
            None => Host::Ipv6(ip),
        },
        ip => ip,
    }
}

impl Closed {
    pub(super) fn new(rules: &Rules) -> Closed {
        let mut blocked = vec![];
        for (n, entry) in rules.blocked_hosts.iter().enumerate() {
            match Blocked::read(entry) {
                Some(host) => blocked.push(host),
                None => tracing::warn!(entry = n + 1, "an entry of blocked_hosts is not a host"),
            }
        }
        Closed {
            daemon: rules.daemon,
            blocked,
        }
    }

    /// What Chrome stops to ask about, as `Fetch.enable` takes it: as little as holds all that may be refused.
    pub(super) fn patterns(&self) -> Vec<Value> {
        let all = |pattern: String| json!({"urlPattern": pattern});
        let port = self.daemon.port();
        let mut patterns = vec![
            all(format!("*:{port}/*")),
            all("file:*".into()),
            all("devtools:*".into()),
            all("filesystem:*".into()),
            all("view-source:*".into()),
            // Chrome's own PDF viewer loads its parts from chrome://resources.
            json!({"urlPattern": "chrome:*", "resourceType": "Document"}),
        ];
        match port {
            80 => patterns.push(all("http://*".into())),
            443 => patterns.push(all("https://*".into())),
            _ => {}
        }
        for blocked in &self.blocked {
            // Not only behind the slashes: a login may stand before the host.
            patterns.push(all(format!("*://*{}*", blocked.host)));
            if let Host::Ipv4(ip) = blocked.host {
                patterns.push(all(format!(
                    "*://*{}*",
                    Host::Ipv6::<&str>(ip.to_ipv6_mapped())
                )));
            }
        }
        patterns
    }

    /// `page` tells that the address is opened as a page, not loaded by one.
    pub(super) fn look(&self, url: &Url, page: bool) -> Look {
        match url.scheme() {
            "http" | "https" | "ws" | "wss" => match self.web(url) {
                Some(why) => Look::Refused(why),
                None => Look::Open,
            },
            "file" => Look::File,
            "data" | "blob" => Look::Open,
            "about" if matches!(url.path(), "blank" | "srcdoc") => Look::Open,
            "chrome" if !page => Look::Open,
            "javascript" => {
                Look::Refused("a script is no address: run it with browser_evaluate".into())
            }
            scheme => {
                let scheme: String = scheme.chars().take(20).collect();
                Look::Refused(format!(
                    "{scheme}: addresses are closed: http, https, file, data and about:blank open"
                ))
            }
        }
    }

    fn web(&self, url: &Url) -> Option<String> {
        let Some(host) = url.host() else {
            return Some("an address without a host is refused".into());
        };
        let host = plain(host.to_owned());
        let port = url.port_or_known_default();
        if port == Some(self.daemon.port())
            && let Some(why) = self.ours(&host)
        {
            return Some(why);
        }
        let blocked = self.blocked.iter().find(|b| b.holds(&host, port))?;
        Some(format!("{} is on the list of blocked hosts", blocked.host))
    }

    /// Why a host on the daemon's port is refused: only another computer's IP address is surely not ours.
    fn ours(&self, host: &Host<String>) -> Option<String> {
        let ip = match host {
            Host::Domain(name) if name != "localhost" && !name.ends_with(".localhost") => {
                return Some(NAME_ON_OUR_PORT.into());
            }
            Host::Domain(_) => None,
            Host::Ipv4(ip) => Some(IpAddr::V4(*ip)),
            // `::127.0.0.1`, the old way to write an IPv4 address.
            Host::Ipv6(ip) if !ip.is_loopback() && !ip.is_unspecified() => {
                Some(ip.to_ipv4().map_or(IpAddr::V6(*ip), IpAddr::V4))
            }
            Host::Ipv6(ip) => Some(IpAddr::V6(*ip)),
        };
        let own = ip.is_none_or(|ip| {
            ip.is_loopback()
                || ip.is_unspecified()
                || self.daemon.ip().is_unspecified()
                || self.daemon.ip() == ip
        });
        own.then(|| {
            format!(
                "port {} of this computer is durablebrowsers itself, which no page may open",
                self.daemon.port()
            )
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn closed(daemon: &str, blocked: &[&str]) -> Closed {
        Closed::new(&Rules {
            daemon: daemon.parse().unwrap(),
            blocked_hosts: blocked.iter().map(ToString::to_string).collect(),
        })
    }

    fn why(rules: &Closed, url: &str) -> String {
        match rules.look(&Url::parse(url).unwrap(), true) {
            Look::Refused(why) => why,
            other => format!("{other:?}"),
        }
    }

    #[test]
    fn the_daemon_is_closed_by_every_name_of_this_computer() {
        let rules = closed("127.0.0.1:4331", &[]);
        for own in [
            "http://127.0.0.1:4331/api",
            "https://127.0.0.1:4331/",
            "ws://127.0.0.1:4331/live",
            "http://127.9.9.9:4331/",
            "http://127.1:4331/",
            "http://2130706433:4331/",
            "http://0x7f.0.0.1:4331/",
            "http://127.0.0.1.:4331/",
            "http://0.0.0.0:4331/",
            "http://[::1]:4331/mcp",
            "http://[::]:4331/",
            "http://[::ffff:127.0.0.1]:4331/",
            "http://[::ffff:0.0.0.0]:4331/",
            "http://[::127.0.0.1]:4331/",
            "http://localhost:4331/",
            "http://LOCALHOST.:4331/",
            "http://a.b.localhost:4331/",
            "http://ada:pw@localhost:4331/",
        ] {
            let said = why(&rules, own);
            assert!(said.contains("is durablebrowsers itself"), "{own}: {said}");
        }
        for name in [
            "http://localtest.me:4331/x",
            "http://127.0.0.1.nip.io:4331/",
        ] {
            let said = why(&rules, name);
            assert!(
                said.contains("may lead to durablebrowsers"),
                "{name}: {said}"
            );
            assert!(!said.contains("nip.io") && !said.contains("localtest"));
        }
        for open in [
            "http://127.0.0.1:4330/",
            "http://localhost:3000/",
            "http://1.2.3.4:4331/",
            "http://[2001:db8::1]:4331/",
            "https://site.example/?to=http://127.0.0.1:4331/",
        ] {
            assert_eq!(why(&rules, open), "Open", "{open}");
        }
        assert!(why(&closed("127.0.0.1:80", &[]), "http://localhost/").contains("itself"));
        assert!(why(&closed("100.64.0.5:4331", &[]), "http://100.64.0.5:4331/").contains("itself"));
        assert!(why(&closed("0.0.0.0:4331", &[]), "http://192.168.0.9:4331/").contains("itself"));
    }

    #[test]
    fn a_blocked_host_is_closed_with_what_is_below_it() {
        let rules = closed(
            "127.0.0.1:4331",
            &[
                "ads.example",
                "*.track.example",
                "München.example",
                "10.0.0.7",
                "::5",
                "dev.example:8080",
                "https://no.host/x",
                "*",
                "",
            ],
        );
        for (url, host) in [
            ("https://ads.example/x", "ads.example"),
            ("https://ADS.example./x", "ads.example"),
            ("https://u:p@a.b.ads.example:444/", "ads.example"),
            ("wss://track.example/", "track.example"),
            ("http://xn--mnchen-3ya.example/", "xn--mnchen-3ya.example"),
            ("http://10.0.0.7:9/", "10.0.0.7"),
            ("http://[::ffff:10.0.0.7]/", "10.0.0.7"),
            ("http://[::5]/", "[::5]"),
            ("http://dev.example:8080/", "dev.example"),
        ] {
            assert_eq!(
                why(&rules, url),
                format!("{host} is on the list of blocked hosts"),
                "{url}"
            );
        }
        for open in [
            "https://bads.example/",
            "https://example/",
            "https://ads.example.org/",
            "https://dev.example/",
            "https://no.host/x",
        ] {
            assert_eq!(why(&rules, open), "Open", "{open}");
        }
    }

    #[test]
    fn only_schemes_of_pages_open() {
        let rules = closed("127.0.0.1:4331", &[]);
        for open in [
            "about:blank",
            "about:blank#x",
            "data:text/html,x",
            "blob:https://a.example/1",
        ] {
            assert_eq!(why(&rules, open), "Open", "{open}");
        }
        assert_eq!(why(&rules, "file:///tmp/x"), "File");
        for closed in [
            "chrome://settings/",
            "about:version",
            "devtools://devtools/bundled/x.html",
            "view-source:https://a.example/",
            "view-source:file:///etc/passwd",
            "filesystem:https://a.example/temporary/x",
            "chrome-extension://abc/x.html",
        ] {
            assert!(
                why(&rules, closed).contains("addresses are closed"),
                "{closed}"
            );
        }
        assert!(why(&rules, "javascript:alert(1)").contains("browser_evaluate"));
        // What Chrome's own PDF viewer is made of.
        let part = Url::parse("chrome://resources/js/assert.js").unwrap();
        assert_eq!(rules.look(&part, false), Look::Open);
    }

    #[test]
    fn chrome_stops_only_for_what_may_be_refused() {
        let patterns = |rules: Closed| -> Vec<String> {
            let of = |p: &Value| p["urlPattern"].as_str().unwrap().to_string();
            rules.patterns().iter().map(of).collect()
        };
        assert_eq!(
            patterns(closed("127.0.0.1:4331", &["ads.example"])),
            [
                "*:4331/*",
                "file:*",
                "devtools:*",
                "filesystem:*",
                "view-source:*",
                "chrome:*",
                "*://*ads.example*",
            ]
        );
        let web = patterns(closed("127.0.0.1:80", &["10.0.0.7"]));
        assert!(web.contains(&"http://*".to_string()));
        assert!(web.contains(&"*://*[::ffff:a00:7]*".to_string()));
    }

    #[test]
    fn the_resolver_closes_the_same() {
        let rules = Rules {
            daemon: "127.0.0.1:4331".parse().unwrap(),
            blocked_hosts: ["ads.example", "10.0.0.7:81", "::5", "[2001:db8::1]:82"]
                .map(String::from)
                .into(),
        };
        let flag = rules.resolver();
        for rule in [
            "MAP localhost:4331 ~NOTFOUND",
            "MAP localhost.:4331 ~NOTFOUND",
            "MAP *.localhost.:4331 ~NOTFOUND",
            "MAP ads.example. ~NOTFOUND",
            "MAP *.ads.example. ~NOTFOUND",
            "MAP [::ffff:a00:7]:81 ~NOTFOUND",
            "MAP ::5 ~NOTFOUND",
            "MAP [2001:db8::1]:82 ~NOTFOUND",
            "MAP 127.*:4331 ~NOTFOUND",
            "MAP ads.example ~NOTFOUND",
            "MAP *.ads.example ~NOTFOUND",
            "MAP 10.0.0.7:81 ~NOTFOUND",
        ] {
            assert!(flag.split(", ").any(|r| r == rule), "{rule} in {flag}");
        }
    }
}
