//! Cookies and localStorage as a file has them: Playwright's storage state. No error quotes a value or a
//! text it was given, and nothing here prints one.

use serde::de::DeserializeOwned;
use serde::{Deserialize, Deserializer, Serialize};
use serde_json::Value;
use url::Url;

use crate::Result;
use crate::error::fail;
use crate::saved::{MAX_STORAGE, fitting};

const BYTES: usize = 4 << 20;
const COOKIES: usize = 2000;
const ORIGINS: usize = 100;
/// Values of localStorage, over all origins.
const VALUES: usize = 2000;

#[derive(Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Cookie {
    pub name: String,
    pub value: String,
    /// `shop.example` for that host alone, `.shop.example` with what is below it.
    pub domain: String,
    pub path: String,
    /// Seconds since 1970, -1 for a session cookie.
    pub expires: f64,
    pub http_only: bool,
    pub secure: bool,
    /// `Strict`, `Lax` or `None`.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub same_site: Option<String>,
    /// The site it is kept apart for. Without it the cookie would come back as one of every site.
    #[serde(
        skip_serializing_if = "Option::is_none",
        deserialize_with = "partition_key"
    )]
    pub partition_key: Option<PartitionKey>,
}

#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct PartitionKey {
    pub top_level_site: String,
    #[serde(default)]
    pub has_cross_site_ancestor: bool,
}

/// One name and value of a storage.
#[derive(Clone, PartialEq, Serialize, Deserialize)]
pub struct Pair {
    pub name: String,
    pub value: String,
}

/// The localStorage of one origin.
#[derive(Clone, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Origin {
    pub origin: String,
    #[serde(default)]
    pub local_storage: Vec<Pair>,
}

/// The logins of a session, in Playwright's storage-state form.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
#[serde(default)]
pub struct Logins {
    pub cookies: Vec<Cookie>,
    pub origins: Vec<Origin>,
}

impl Default for Cookie {
    fn default() -> Cookie {
        Cookie {
            name: String::new(),
            value: String::new(),
            domain: String::new(),
            path: "/".into(),
            expires: -1.0,
            http_only: false,
            secure: false,
            same_site: None,
            partition_key: None,
        }
    }
}

impl std::fmt::Debug for Cookie {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "Cookie({} of {}{})", self.name, self.domain, self.path)
    }
}

impl std::fmt::Debug for Pair {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "Pair({})", self.name)
    }
}

impl std::fmt::Debug for Origin {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(
            f,
            "Origin({}, {} values)",
            self.origin,
            self.local_storage.len()
        )
    }
}

/// The key as Chrome gives it, or as Playwright writes it: the site alone.
fn partition_key<'de, D: Deserializer<'de>>(
    from: D,
) -> std::result::Result<Option<PartitionKey>, D::Error> {
    #[derive(Deserialize)]
    #[serde(untagged)]
    enum Either {
        Key(PartitionKey),
        Site(String),
    }
    Ok(match Option::<Either>::deserialize(from)? {
        Some(Either::Key(key)) => Some(key),
        Some(Either::Site(site)) if !site.is_empty() => Some(PartitionKey {
            top_level_site: site,
            has_cross_site_ancestor: false,
        }),
        _ => None,
    })
}

impl Cookie {
    /// The cookie for the host of an address, in place of a domain.
    pub fn at(mut self, address: &str) -> Result<Cookie> {
        let url = Url::parse(address).ok();
        let web = url.filter(|u| matches!(u.scheme(), "http" | "https"));
        let Some((url, host)) = web.and_then(|u| u.host_str().map(str::to_string).map(|h| (u, h)))
        else {
            fail!(Argument, "a cookie's url is an http or https address");
        };
        self.domain = host;
        self.secure |= url.scheme() == "https";
        Ok(self)
    }

    /// What is wrong with a cookie, by its place in a list and never by its text.
    pub(crate) fn check(&self, number: usize) -> Result<()> {
        if self.name.is_empty() || self.domain.is_empty() {
            fail!(Argument, "cookie {number} needs a name and a domain");
        }
        let same_site = self.same_site.as_deref();
        if !matches!(same_site, None | Some("Strict" | "Lax" | "None")) {
            fail!(Argument, "cookie {number}: sameSite is Strict, Lax or None");
        }
        // Chrome drops such a cookie without a word.
        if same_site == Some("None") && !self.secure {
            fail!(
                Argument,
                "cookie {number}: sameSite None needs secure: true"
            );
        }
        Ok(())
    }

    /// Whether both have one place in the browser, as far as their texts tell: Chrome writes a domain with
    /// other letters in its own way.
    pub(super) fn is_at(&self, other: &Cookie) -> bool {
        let domain = |c: &Cookie| c.domain.trim_start_matches('.').to_lowercase();
        let path = |c: &Cookie| match c.path.as_str() {
            "" => "/".to_string(),
            path => path.to_string(),
        };
        self.name == other.name
            && path(self) == path(other)
            && (!other.domain.is_ascii() || domain(self) == domain(other))
    }

    /// Whether a site has it, given as a host or an address: the site's own, one of a domain above it (which
    /// it sends too), or of one below.
    pub fn is_of(&self, site: &str) -> bool {
        let host = match Url::parse(site) {
            Ok(url) if site.contains("://") => url.host_str().unwrap_or_default().to_string(),
            _ => site.to_string(),
        };
        let host = host.trim_start_matches('.').to_lowercase();
        let domain = self.domain.trim_start_matches('.').to_lowercase();
        let under = |a: &str, b: &str| a.strip_suffix(b).is_some_and(|a| a.ends_with('.'));
        !host.is_empty()
            && !domain.is_empty()
            && (host == domain || under(&host, &domain) || under(&domain, &host))
    }
}

/// Whether a text is an origin as a browser writes one: scheme, host and port, nothing more.
pub(super) fn check_origin(origin: &str) -> Result<()> {
    if origin_of(origin).as_deref() != Some(origin) {
        fail!(
            Argument,
            "an origin of the state is not scheme://host[:port] of an http or https site"
        );
    }
    Ok(())
}

/// The origin of an address as a page has it, `None` for one that has none.
pub(crate) fn origin_of(address: &str) -> Option<String> {
    let url = Url::parse(address).ok()?;
    matches!(url.scheme(), "http" | "https").then(|| url.origin().ascii_serialization())
}

impl Origin {
    /// Without its largest values, as far as it has more than is kept of one page.
    pub fn trimmed(mut self) -> Origin {
        let items = self.local_storage.into_iter().map(|p| (p.name, p.value));
        let (kept, _) = fitting(items.collect(), MAX_STORAGE);
        let pair = |(name, value)| Pair { name, value };
        self.local_storage = kept.into_iter().map(pair).collect();
        self
    }
}

impl Logins {
    /// Reads what the daemon itself kept of a session. The browser gave it, so none of the limits for a file
    /// holds, and what cannot be read is left out: the rest is worth more than nothing.
    pub fn kept(record: &Value) -> Logins {
        fn all<T: DeserializeOwned>(list: &Value) -> Vec<T> {
            let list = list.as_array().into_iter().flatten();
            list.filter_map(|one| T::deserialize(one).ok()).collect()
        }
        Logins {
            cookies: all(&record["cookies"]),
            origins: all(&record["origins"]),
        }
    }

    /// Reads a storage state and checks all of it.
    pub fn parse(data: &[u8]) -> Result<Logins> {
        if data.len() > BYTES {
            fail!(Argument, "the state is over {} MB", BYTES >> 20);
        }
        let Ok(logins) = serde_json::from_slice::<Logins>(data) else {
            fail!(
                Argument,
                "the state is not Playwright's storage-state JSON: {{cookies: [...], origins: [...]}}"
            );
        };
        if logins.cookies.len() > COOKIES || logins.origins.len() > ORIGINS {
            fail!(
                Argument,
                "a state holds at most {COOKIES} cookies and {ORIGINS} origins"
            );
        }
        let values: usize = logins.origins.iter().map(|o| o.local_storage.len()).sum();
        if values > VALUES {
            fail!(
                Argument,
                "a state holds at most {VALUES} localStorage values"
            );
        }
        for origin in &logins.origins {
            check_origin(&origin.origin)?;
        }
        for (n, cookie) in logins.cookies.iter().enumerate() {
            cookie.check(n + 1)?;
        }
        Ok(logins)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_state_is_checked_and_never_quoted() {
        let many = format!(
            r#"{{"cookies": [{}]}}"#,
            vec![r#"{"name":"a","value":"v","domain":"x.test"}"#; COOKIES + 1].join(",")
        );
        for (state, why) in [
            ("not json hunter2", "not Playwright's"),
            (
                r#"{"cookies": [{"name": 5, "value": "hunter2"}]}"#,
                "not Playwright's",
            ),
            (
                r#"{"cookies": [{"name": "a", "value": "hunter2"}]}"#,
                "cookie 1 needs a name and a domain",
            ),
            (
                r#"{"origins": [{"origin": "ftp://x.test"}]}"#,
                "not scheme://host",
            ),
            (
                r#"{"origins": [{"origin": "https://x.test/p?q=hunter2"}]}"#,
                "not scheme://host",
            ),
            (
                r#"{"origins": [{"origin": "https://ada:hunter2@x.test"}]}"#,
                "not scheme://host",
            ),
            (
                r#"{"cookies": [{"name": "a", "domain": "x.test", "sameSite": "hunter2"}]}"#,
                "sameSite is Strict, Lax or None",
            ),
            (
                r#"{"cookies": [{"name": "a", "domain": "x.test", "sameSite": "None"}]}"#,
                "needs secure",
            ),
            (many.as_str(), "at most 2000 cookies"),
        ] {
            let e = Logins::parse(state.as_bytes()).unwrap_err();
            assert!(e.text.contains(why) && !e.text.contains("hunter2"), "{e}");
        }
        assert!(Logins::parse(&vec![b' '; BYTES + 1]).is_err());
    }

    #[test]
    fn what_was_kept_is_read_however_large_or_odd() {
        let mut cookies = vec![serde_json::json!({"name": "", "value": "v", "domain": "x.test"})];
        cookies.push(serde_json::json!({"name": 5}));
        let one = serde_json::json!({"name": "a", "value": "v", "domain": "x.test"});
        cookies.extend(vec![one; COOKIES + 1]);
        let value = serde_json::json!({"name": "k", "value": "x".repeat(BYTES)});
        let record = serde_json::json!({
            "cookies": cookies,
            "origins": [{"origin": "https://x.test", "localStorage": [value, {"name": "token", "value": "t"}]}, 5],
        });
        assert!(Logins::parse(record.to_string().as_bytes()).is_err());
        let kept = Logins::kept(&record);
        assert_eq!((kept.cookies.len(), kept.origins.len()), (COOKIES + 2, 1));
        assert_eq!(Logins::kept(&Value::Null), Logins::default());

        // What is saved of an origin has a limit; a token is small.
        let origin = kept.origins[0].clone().trimmed();
        assert_eq!(origin.local_storage.len(), 1);
        assert_eq!(origin.local_storage[0].name, "token");
    }

    #[test]
    fn a_state_comes_back_as_it_was() {
        let state = r#"{"cookies":[{"name":"sid","value":"v","domain":".x.test","path":"/","expires":-1.0,"httpOnly":true,"secure":true,"sameSite":"None","partitionKey":{"topLevelSite":"https://top.test","hasCrossSiteAncestor":true}}],"origins":[{"origin":"https://x.test:8443","localStorage":[{"name":"k","value":"v"}]}]}"#;
        let logins = Logins::parse(state.as_bytes()).unwrap();
        assert_eq!(serde_json::to_string(&logins).unwrap(), state);
        // As Playwright writes the key, and with what this one does not read.
        let theirs = r#"{"cookies":[{"name":"a","value":"v","domain":"x.test","path":"/","expires":1.5,"httpOnly":false,"secure":true,"sameSite":"Lax","partitionKey":"https://top.test","_crHasCrossSiteAncestor":false}],"origins":[{"origin":"http://localhost:3000","localStorage":[],"indexedDB":[]}]}"#;
        let logins = Logins::parse(theirs.as_bytes()).unwrap();
        let key = logins.cookies[0].partition_key.as_ref().unwrap();
        assert_eq!(key.top_level_site, "https://top.test");
        let printed = format!("{logins:?}");
        assert!(printed.contains("Cookie(a of x.test/)") && !printed.contains("\"v\""));
    }

    #[test]
    fn a_cookie_belongs_to_a_site() {
        for (domain, site, of) in [
            ("shop.test", "shop.test", true),
            (".shop.test", "https://www.shop.test/a?b=c", true),
            ("api.shop.test", "shop.test", true),
            ("shop.test", "notshop.test", false),
            ("other.test", "shop.test", false),
            ("", "shop.test", false),
            ("shop.test", "", false),
        ] {
            let cookie = Cookie {
                domain: domain.into(),
                ..Cookie::default()
            };
            assert_eq!(cookie.is_of(site), of, "{domain} {site}");
        }
        let cookie = Cookie::default().at("https://shop.test:444/x").unwrap();
        assert!(cookie.domain == "shop.test" && cookie.secure && cookie.path == "/");
        assert!(Cookie::default().at("file:///x").is_err());
    }
}
