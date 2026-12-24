//! A page without its pictures, videos, fonts or some hosts: it loads faster and costs less.

use std::net::IpAddr;

use serde::{Deserialize, Serialize};

use crate::error::fail;
use crate::{Page, Result, intercept};

/// What a page does without. A page's own address, and a frame's, is never held back.
#[derive(Clone, Debug, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default, deny_unknown_fields)]
pub struct Light {
    pub images: bool,
    pub media: bool,
    pub fonts: bool,
    /// Hosts: `example.com`, `*.example.com`, `example.com:8080`, `example.com:8000-8999`, `[::1]:443`.
    pub block: Vec<String>,
}

const MOST_HOSTS: usize = 100;

/// A host as a pattern: one, or all below one, at every port or some.
#[derive(Clone, Debug, PartialEq)]
pub(crate) struct Host {
    name: String,
    below: bool,
    ports: Option<(u16, u16)>,
}

impl Host {
    pub(crate) fn parse(text: &str) -> Result<Host> {
        let bad = |why: &str| {
            crate::Error::new(
                crate::Kind::Argument,
                format!(
                    "light.block: {why}: such as \"example.com\", \"*.example.com\", \"example.com:8080\""
                ),
            )
        };
        let text = text.trim().to_lowercase();
        if text.is_empty() || text.len() > 260 {
            return Err(bad("a host is empty or longer than 260 characters"));
        }
        let (name, ports) = match text.strip_prefix('[') {
            Some(rest) => {
                let (ip, rest) = rest
                    .split_once(']')
                    .ok_or_else(|| bad("an IPv6 address needs its closing bracket"))?;
                if !matches!(ip.parse(), Ok(IpAddr::V6(_))) {
                    return Err(bad("not an IPv6 address"));
                }
                let ports = match rest.strip_prefix(':') {
                    None if rest.is_empty() => None,
                    Some(ports) => Some(ports),
                    None => return Err(bad("only a port may follow an IPv6 address")),
                };
                (ip, ports)
            }
            None => match text.split_once(':') {
                Some((_, ports)) if ports.contains(':') => {
                    return Err(bad("an IPv6 address is written in brackets"));
                }
                Some((name, ports)) => (name, Some(ports)),
                None => (text.as_str(), None),
            },
        };
        let port = |p: &str| p.parse::<u16>().ok().filter(|n| *n > 0);
        let ports = match ports {
            None => None,
            Some(ports) => {
                let (low, high) = ports.split_once('-').unwrap_or((ports, ports));
                match (port(low), port(high)) {
                    (Some(low), Some(high)) if low <= high => Some((low, high)),
                    _ => return Err(bad("a port is 1 to 65535, or a range like 4300-4399")),
                }
            }
        };
        let (below, name) = match name.strip_prefix("*.") {
            Some(name) => (true, name),
            None => (false, name),
        };
        let name = name.trim_end_matches('.');
        if let Ok(ip) = name.parse::<IpAddr>() {
            if below {
                return Err(bad("a wildcard stands before a name, not an IP address"));
            }
            return Ok(Host {
                name: ip.to_canonical().to_string(),
                below,
                ports,
            });
        }
        let label = |l: &str| {
            (1..=63).contains(&l.len())
                && l.bytes()
                    .all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
        };
        if !name.split('.').all(label) {
            return Err(bad(
                "a host is a name of letters, digits and dashes, with \"*.\" only in front",
            ));
        }
        Ok(Host {
            name: name.into(),
            below,
            ports,
        })
    }

    fn matches(&self, host: &str, port: u16) -> bool {
        if self
            .ports
            .is_some_and(|(low, high)| !(low..=high).contains(&port))
        {
            return false;
        }
        if self.below {
            host.strip_suffix(&self.name)
                .is_some_and(|before| before.ends_with('.'))
        } else {
            host == self.name
        }
    }

    /// What Chrome is asked to stop: a little more than this host, as a pattern reads the whole address.
    pub(crate) fn urls(&self) -> [String; 2] {
        let star = if self.below { "*." } else { "" };
        let name = if self.name.contains(':') {
            format!("[{}]", self.name)
        } else {
            self.name.clone()
        };
        [format!("*://{star}{name}/*"), format!("*://{star}{name}:*")]
    }
}

/// Scheme, host and port of an address as Chrome writes it.
pub(crate) fn origin(url: &str) -> Option<(&str, String, u16)> {
    let (scheme, rest) = url.split_once("://")?;
    let place = &rest[..rest.find(['/', '?', '#']).unwrap_or(rest.len())];
    let place = place.rsplit_once('@').map_or(place, |(_, place)| place);
    let (host, port) = match place.strip_prefix('[') {
        Some(v6) => {
            let (host, port) = v6.split_once(']')?;
            (host, port.strip_prefix(':'))
        }
        None => match place.split_once(':') {
            Some((host, port)) => (host, Some(port)),
            None => (place, None),
        },
    };
    let port = match port {
        Some(port) => port.parse().ok()?,
        None if matches!(scheme, "https" | "wss") => 443,
        None => 80,
    };
    let host = host.trim_end_matches('.').to_lowercase();
    let host = match host.parse::<IpAddr>() {
        Ok(ip) => ip.to_canonical().to_string(),
        Err(_) => host,
    };
    (!host.is_empty()).then_some((scheme, host, port))
}

impl Light {
    /// Whether anything is left out.
    pub fn is_on(&self) -> bool {
        self.images || self.media || self.fonts || !self.block.is_empty()
    }

    pub(crate) fn hosts(&self) -> Result<Vec<Host>> {
        if self.block.len() > MOST_HOSTS {
            fail!(Argument, "light.block: at most {MOST_HOSTS} hosts");
        }
        self.block.iter().map(|text| Host::parse(text)).collect()
    }

    /// Whether a request is held back. `kind` is Chrome's word for what it loads.
    pub(crate) fn blocks(&self, hosts: &[Host], url: &str, kind: &str) -> bool {
        match kind {
            "Document" => return false,
            "Image" if self.images => return true,
            "Media" if self.media => return true,
            "Font" if self.fonts => return true,
            _ => {}
        }
        origin(url).is_some_and(|(_, host, port)| hosts.iter().any(|h| h.matches(&host, port)))
    }
}

impl Page {
    /// What the page does without.
    pub fn light(&self) -> Light {
        self.parts().intercept.lock().light.clone()
    }

    /// Holds back what the page shall do without, from the next request on.
    pub async fn set_light(&self, light: &Light) -> Result<()> {
        let hosts = light.hosts()?;
        {
            let mut state = self.parts().intercept.lock();
            if state.light == *light {
                return Ok(());
            }
            state.light = light.clone();
            state.hosts = hosts;
        }
        intercept::apply(self).await
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn requests_are_held_back_by_kind_and_host() {
        let light = Light {
            images: true,
            block: vec![
                "*.Ads.example".into(),
                "cdn.example:8000-8999".into(),
                "[::1]:81".into(),
            ],
            ..Light::default()
        };
        let hosts = light.hosts().unwrap();
        for (url, kind, held) in [
            ("https://site.example/a.png", "Image", true),
            ("https://site.example/a.mp4", "Media", false),
            ("https://site.example/a.woff2", "Font", false),
            ("https://x.ads.example/t.js", "Script", true),
            ("https://ads.example/t.js", "Script", false),
            ("https://badads.example/t.js", "Script", false),
            ("https://cdn.example:8500/a.js", "Script", true),
            ("https://cdn.example:9000/a.js", "Script", false),
            ("https://cdn.example/a.js", "Script", false),
            ("https://x.ads.example/frame", "Document", false),
            ("http://[::1]:81/a.js", "Script", true),
            (
                "https://site.example/?u=https://x.ads.example/",
                "Script",
                false,
            ),
        ] {
            assert_eq!(light.blocks(&hosts, url, kind), held, "{kind} {url}");
        }
    }

    #[test]
    fn a_host_that_cannot_be_one_is_refused() {
        for bad in [
            "",
            "a b",
            "a*b.example",
            "*.10.0.0.1",
            "a.example:0",
            "a.example:9-8",
            "::1",
            "[::1",
            "a..b",
        ] {
            assert!(Host::parse(bad).is_err(), "{bad:?}");
        }
        assert!(serde_json::from_str::<Light>(r#"{"video": true}"#).is_err());
        let light: Light = serde_json::from_str(r#"{"fonts": true}"#).unwrap();
        assert!(light.fonts && light.is_on() && !light.images);
    }
}
