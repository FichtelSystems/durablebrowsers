//! Cookies and whole logins. A cookie's value is a secret: it is in an answer only when it was asked for, and
//! in no error.

use page::{Cookie, Error, Kind, Logins, clean};
use serde::Deserialize;
use serde_json::Value;

use crate::Result;
use crate::call::{On, Said};
use crate::files;
use crate::pictures::write_private;
use crate::tabs::shown;
use crate::tool::{Tool, on_page};

pub(crate) const TOOLS: &[Tool] = &[
    Tool {
        name: "browser_cookies",
        title: "Cookies",
        description: "get, set or clear cookies, by site. Values only with values: true.",
        schema: r#"{"type": "object", "properties": {
            "action": {"enum": ["get", "set", "clear"], "description": "Default get."},
            "site": {"type": "string", "description": "A host, with its parents and subdomains."},
            "cookie": {"type": "string", "description": "Only the one of this name."},
            "values": {"type": "boolean"},
            "limit": {"type": "integer", "description": "Default 50."},
            "offset": {"type": "integer"},
            "all": {"type": "boolean", "description": "clear every cookie."},
            "cookies": {"type": "array", "maxItems": 100, "description": "For set.", "items": {"type": "object", "required": ["name", "value"], "properties": {
                "name": {"type": "string"}, "value": {"type": "string"}, "domain": {"type": "string"}, "url": {"type": "string", "description": "Instead of domain."},
                "path": {"type": "string"}, "expires": {"type": "number", "description": "Unix seconds."},
                "httpOnly": {"type": "boolean"}, "secure": {"type": "boolean"}, "sameSite": {"enum": ["Strict", "Lax", "None"]}}}},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(cookies),
        ..Tool::PLAIN
    },
    Tool {
        name: "browser_state",
        title: "Export and import logins",
        description: "export cookies and the page's localStorage as Playwright's storage state into a file, or import one.",
        schema: r#"{"type": "object", "required": ["action"], "properties": {
            "action": {"enum": ["export", "import"]},
            "file": {"type": "string", "description": "A .json of your project or the temporary folder."},
            "inline": {"type": "boolean", "description": "export: answer with the JSON, secrets included."},
            "state": {"type": "object", "description": "import: {cookies, origins} instead of a file."},
            {session}}}"#,
        hidden: &["wait"],
        run: on_page!(state),
        ..Tool::PLAIN
    },
];

const VALUE: usize = 200;
const NAME: usize = 80;
/// The most of a state that goes into an answer.
const INLINE: usize = 64 << 10;

fn wrong(text: impl Into<String>) -> Error {
    Error::new(Kind::Argument, text)
}

fn count(n: usize, word: &str) -> String {
    match n {
        1 => format!("1 {word}"),
        n => format!("{n} {word}s"),
    }
}

#[derive(Deserialize)]
#[serde(default, rename_all = "camelCase")]
#[derive(Default)]
struct Cookies {
    action: String,
    site: String,
    cookie: String,
    values: bool,
    limit: usize,
    offset: usize,
    all: bool,
    cookies: Vec<Given>,
}

#[derive(Deserialize)]
#[serde(default, rename_all = "camelCase")]
#[derive(Default)]
struct Given {
    name: String,
    value: String,
    domain: String,
    url: String,
    path: String,
    expires: Option<f64>,
    http_only: bool,
    secure: bool,
    same_site: Option<String>,
}

impl Given {
    fn cookie(self) -> Result<Cookie> {
        let cookie = Cookie {
            name: self.name,
            value: self.value,
            domain: self.domain,
            path: self.path,
            expires: self.expires.unwrap_or(-1.0),
            http_only: self.http_only,
            secure: self.secure,
            same_site: self.same_site,
            ..Cookie::default()
        };
        match self.url.as_str() {
            "" => Ok(cookie),
            url => cookie.at(url),
        }
    }
}

async fn cookies(on: &On<'_>, a: Cookies) -> Result<Said> {
    let is_meant = |c: &Cookie| {
        (a.site.is_empty() || c.is_of(&a.site)) && (a.cookie.is_empty() || c.name == a.cookie)
    };
    match a.action.as_str() {
        "set" => {
            if a.cookies.is_empty() {
                return Err(wrong("set needs `cookies`: [{name, value, domain}]."));
            }
            let set: Vec<_> = a
                .cookies
                .into_iter()
                .map(Given::cookie)
                .collect::<Result<_>>()?;
            on.page.set_cookies(&set).await?;
            Ok(Said::note(format!("set {}", count(set.len(), "cookie"))))
        }
        "clear" if a.all => {
            on.page.clear_cookies().await?;
            Ok(Said::note("cleared all cookies"))
        }
        "clear" => {
            if a.site.is_empty() && a.cookie.is_empty() {
                return Err(wrong(
                    "clear needs a `site`, a `cookie`'s name, or all: true.",
                ));
            }
            let mut all = on.page.cookies().await?;
            all.retain(is_meant);
            on.page.delete_cookies(&all).await?;
            Ok(Said::note(format!(
                "cleared {}",
                count(all.len(), "cookie")
            )))
        }
        _ => {
            if a.values {
                untold(on)?;
            }
            let mut all = on.page.cookies().await?;
            all.retain(is_meant);
            all.sort_by(|a, b| (&a.domain, &a.name).cmp(&(&b.domain, &b.name)));
            let limit = if a.limit == 0 { 50 } else { a.limit.min(200) };
            let mut said = Said::note(count(all.len(), "cookie"));
            for cookie in all.iter().skip(a.offset).take(limit) {
                said.body += &line(cookie, a.values, &|text| on.page.scrub(text));
            }
            let end = a.offset + limit;
            if end < all.len() {
                said.body += &format!("… {} more: \"offset\": {end}\n", all.len() - end);
            }
            Ok(said)
        }
    }
}

/// Refuses to give out what a site keeps once a stored secret was filled: it may have kept that, in a form
/// that nobody can mask.
fn untold(on: &On<'_>) -> Result<()> {
    if !on.page.secret_filled() {
        return Ok(());
    }
    Err(Error::new(
        Kind::Refused,
        "a stored secret was filled in this browser, and the site may keep it in its cookies or \
         storage: browser_cookies without values shows their names, and browser_open {\"new\": true} opens \
         another browser, whose cookies and state can be read until a secret is filled there",
    ))
}

/// A cookie as a line, its value only when it was asked for. `scrub` sees each text before it is cut.
fn line(c: &Cookie, values: bool, scrub: &dyn Fn(&str) -> String) -> String {
    let shown = |text: &str, most| clean(&scrub(text), most);
    let mut line = format!(
        "{} · {}{}",
        shown(&c.name, NAME),
        shown(&c.domain, NAME),
        shown(&c.path, NAME)
    );
    line += &if c.expires > 0.0 {
        format!(" · expires {}", day(c.expires as i64))
    } else {
        " · session".to_string()
    };
    for (is, word) in [
        (c.partition_key.is_some(), "partitioned"),
        (c.http_only, "httpOnly"),
        (c.secure, "secure"),
    ] {
        if is {
            line += &format!(" · {word}");
        }
    }
    if let Some(same_site) = &c.same_site {
        line += &format!(" · sameSite {same_site}");
    }
    if values {
        let long = c.value.chars().count();
        line += &format!(" · value {:?}", shown(&c.value, VALUE));
        if long > VALUE {
            line += &format!(" ({long} characters)");
        }
    }
    line + "\n"
}

/// `2027-01-31` of seconds since 1970.
fn day(seconds: i64) -> String {
    // Days to a date, counted from the first of March of the year 0: leap days come last then.
    let days = seconds.div_euclid(86_400) + 719_468;
    let era = days.div_euclid(146_097);
    let of_era = days.rem_euclid(146_097);
    let year = (of_era - of_era / 1460 + of_era / 36_524 - of_era / 146_096) / 365;
    let of_year = of_era - (365 * year + year / 4 - year / 100);
    let month = (5 * of_year + 2) / 153;
    let day = of_year - (153 * month + 2) / 5 + 1;
    let month = if month < 10 { month + 3 } else { month - 9 };
    let year = year + era * 400 + i64::from(month <= 2);
    format!("{year}-{month:02}-{day:02}")
}

#[derive(Deserialize)]
struct State {
    action: String,
    file: Option<String>,
    #[serde(default)]
    inline: bool,
    state: Option<Value>,
}

async fn state(on: &On<'_>, a: State) -> Result<Said> {
    if a.action == "import" {
        return bring(on, a).await;
    }
    untold(on)?;
    let logins = Logins {
        cookies: on.page.cookies().await?,
        origins: on.page.local_storage().await?.into_iter().collect(),
    };
    let values: usize = logins.origins.iter().map(|o| o.local_storage.len()).sum();
    let mut what = count(logins.cookies.len(), "cookie");
    if values > 0 {
        what += &format!(" and {} of localStorage", count(values, "value"));
    }
    let json = serde_json::to_string_pretty(&logins).map_err(|e| {
        Error::new(
            Kind::Browser,
            format!("The state could not be written: {e}."),
        )
    })?;
    if a.inline && json.len() <= INLINE {
        return Ok(Said {
            note: format!("exported {what}: secrets, keep them out of logs"),
            body: json + "\n",
            ..Said::default()
        });
    }
    // Not into the temporary folder, which others read.
    let (file, whose) = match a.file {
        Some(to) => (files::writable(on, &to, &["json"])?, ""),
        None => (
            files::own(on, &format!("{}.json", store::new_id("state-", 10)))?,
            ", which goes with this browser (give a `file` of your project to import it into another one)",
        ),
    };
    write_private(&file, json.into_bytes()).await?;
    Ok(Said::note(format!(
        "exported {what} to {}{whose}: secrets, delete the file when it has served",
        shown(&file)
    )))
}

async fn bring(on: &On<'_>, a: State) -> Result<Said> {
    let data = match (a.file, a.state) {
        (Some(_), Some(_)) => return Err(wrong("Give a file or a state, not both.")),
        (None, None) => return Err(wrong("import needs a `file` or a `state`.")),
        (Some(file), None) => files::read(on, &file, files::UPLOAD).await?.1,
        (None, Some(state)) => state.to_string().into_bytes(),
    };
    let logins = Logins::parse(&data)?;
    on.page.set_cookies(&logins.cookies).await?;
    on.page.put_local_storage(&logins.origins).await?;
    let mut note = format!("imported {}", count(logins.cookies.len(), "cookie"));
    if !logins.origins.is_empty() {
        note += &format!(
            " and the localStorage of {}, written into this tab's next page of each",
            count(logins.origins.len(), "site")
        );
    }
    Ok(Said::note(note + ". Load the site to use them"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_cookie_shows_its_value_only_when_asked() {
        let cookie = Cookie {
            name: "sid".into(),
            value: "s3cret".into(),
            domain: "a.example".into(),
            path: "/".into(),
            expires: 1_798_675_200.0,
            http_only: true,
            ..Cookie::default()
        };
        let as_it_is = |text: &str| text.to_string();
        assert_eq!(
            line(&cookie, false, &as_it_is),
            "sid · a.example/ · expires 2026-12-31 · httpOnly\n"
        );
        assert!(line(&cookie, true, &as_it_is).ends_with(" · value \"s3cret\"\n"));

        // What must not be shown stands over the cut.
        let long = Cookie {
            value: format!("{}s3cret", "x".repeat(VALUE - 3)),
            ..cookie
        };
        let line = line(&long, true, &|text| text.replace("s3cret", "••••"));
        assert!(line.contains("x•••") && !line.contains("s3"), "{line}");
    }

    #[test]
    fn a_day_is_the_calendars() {
        for (seconds, said) in [
            (0, "1970-01-01"),
            (951_782_400, "2000-02-29"),
            (1_709_251_199, "2024-02-29"),
            (1_709_251_200, "2024-03-01"),
            (4_102_444_800, "2100-01-01"),
        ] {
            assert_eq!(day(seconds), said);
        }
    }
}
