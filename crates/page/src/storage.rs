//! Cookies and localStorage, read and written. What Chrome says of a cookie it refuses is dropped: it may
//! quote the value.

mod brought;
mod logins;

use std::collections::HashMap;
use std::time::SystemTime;

use cdp::{Conn, Session};
use serde::Deserialize;
use serde_json::{Value, json};

use crate::error::fail;
use crate::world::NAME;
use crate::{Error, Kind, Page, Result, Tabs};
pub(crate) use brought::Waiting;
use logins::check_origin;
pub(crate) use logins::origin_of;
pub use logins::{Cookie, Logins, Origin, Pair, PartitionKey};

#[derive(Default)]
pub(crate) struct State {
    /// The browser context of the tab, once asked: `Some(None)` is the browser's own.
    context: Option<Option<String>>,
    /// The scripts that wait for the next document of an origin in this tab.
    waiting: HashMap<String, String>,
    /// Those of what the session brought along, which wait in every tab.
    brought: HashMap<String, String>,
}

/// The main frame shows another document: what waited for its origin has run, before its own scripts.
pub(crate) fn new_document(page: &Page, url: &str) {
    let Some(origin) = origin_of(url) else { return };
    if let Some(tabs) = page.tabs() {
        tabs.arrived(&origin);
    }
    let ran = page.parts().storage.lock().waiting.remove(&origin);
    if let Some(script) = ran {
        let session = page.session().clone();
        tokio::spawn(async move { drop_script(&session, &script).await });
    }
}

async fn drop_script(session: &Session, script: &str) {
    let params = json!({"identifier": script});
    let _ = session
        .tell("Page.removeScriptToEvaluateOnNewDocument", params)
        .await;
}

fn with_context(context: Option<&str>, mut params: Value) -> Value {
    if let Some(context) = context {
        params["browserContextId"] = context.into();
    }
    params
}

/// Every cookie of a browser context, `None` for the browser's own.
pub async fn context_cookies(conn: &Conn, context: Option<&str>) -> Result<Vec<Cookie>> {
    #[derive(Deserialize)]
    struct Answer {
        cookies: Vec<Cookie>,
    }
    let answer: Answer = conn
        .browser()
        .call("Storage.getCookies", with_context(context, json!({})))
        .await
        .map_err(|e| said(&e, "the browser did not give its cookies"))?;
    let mut cookies = answer.cookies;
    for cookie in &mut cookies {
        // What Chrome takes one without it for.
        cookie.same_site.get_or_insert_with(|| "Lax".into());
    }
    Ok(cookies)
}

/// Writes cookies back into a browser context. One that Chrome refuses is left out: the others are worth
/// more than none.
pub async fn put_context_cookies(
    conn: &Conn,
    context: Option<&str>,
    cookies: &[Cookie],
) -> Result<()> {
    let refused = put(conn, context, cookies).await?;
    if !refused.is_empty() {
        tracing::warn!(cookies = refused.len(), "the browser refused cookies");
    }
    Ok(())
}

/// Sets cookies, and answers with the places of those that Chrome refused.
async fn put(conn: &Conn, context: Option<&str>, cookies: &[Cookie]) -> Result<Vec<usize>> {
    let params: Vec<Value> = cookies.iter().map(param).collect();
    if params.is_empty() {
        return Ok(vec![]);
    }
    let browser = conn.browser();
    let set = |cookies: Value| {
        browser.tell(
            "Storage.setCookies",
            with_context(context, json!({"cookies": cookies})),
        )
    };
    let failed = |e: &cdp::Error| said(e, "the browser took no cookies");
    match set(params.clone().into()).await {
        Ok(()) => return Ok(vec![]),
        Err(e) if e.is_lost() => return Err(failed(&e)),
        Err(_) => {}
    }
    // Chrome takes all or none, and does not say which one it means.
    let mut refused = vec![];
    for (n, param) in params.into_iter().enumerate() {
        match set(json!([param])).await {
            Ok(()) => {}
            Err(e) if e.is_lost() => return Err(failed(&e)),
            Err(_) => refused.push(n + 1),
        }
    }
    Ok(refused)
}

/// A cookie as `Storage.setCookies` takes it: only what it has.
fn param(cookie: &Cookie) -> Value {
    let mut param = json!({
        "name": cookie.name,
        "value": cookie.value,
        "domain": cookie.domain,
        "path": if cookie.path.is_empty() { "/" } else { &cookie.path },
        "httpOnly": cookie.http_only,
        "secure": cookie.secure,
    });
    if cookie.expires > 0.0 {
        param["expires"] = cookie.expires.into();
    }
    if let Some(same_site) = &cookie.same_site {
        param["sameSite"] = same_site.as_str().into();
    }
    if let Some(key) = &cookie.partition_key {
        param["partitionKey"] = json!(key);
    }
    param
}

fn said(e: &cdp::Error, what: &str) -> Error {
    let kind = if e.is_lost() {
        Kind::Ended
    } else {
        Kind::Browser
    };
    Error::new(kind, what)
}

impl Tabs {
    /// Takes out of logins each cookie and each value that holds a stored secret, which stays off the disk.
    pub fn unstore(&self, logins: &mut Logins) {
        let has = |text: &String| self.0.book.has_stored(text);
        (logins.cookies).retain(|c| ![&c.name, &c.value, &c.path].into_iter().any(has));
        for origin in &mut logins.origins {
            (origin.local_storage).retain(|pair| !has(&pair.name) && !has(&pair.value));
        }
    }
}

impl Page {
    /// The browser context the tab is in. Asked on the tab's own session, Chrome would answer with the
    /// cookies of the browser's own context, whatever the tab's is.
    async fn context(&self) -> Result<Option<String>> {
        if let Some(known) = &self.parts().storage.lock().context {
            return Ok(known.clone());
        }
        let browser = self.conn().browser();
        let info: Value = browser
            .call("Target.getTargetInfo", json!({"targetId": self.target()}))
            .await?;
        let all: Value = browser.call("Target.getBrowserContexts", ()).await?;
        let id = info["targetInfo"]["browserContextId"].as_str();
        // The browser's own is in no list, and has no name that these calls take.
        let made = all["browserContextIds"]
            .as_array()
            .is_some_and(|all| all.iter().any(|one| one.as_str() == id));
        let context = id.filter(|_| made).map(str::to_string);
        self.parts().storage.lock().context = Some(context.clone());
        Ok(context)
    }

    /// The session's cookies, of every site.
    pub async fn cookies(&self) -> Result<Vec<Cookie>> {
        context_cookies(self.conn(), self.context().await?.as_deref()).await
    }

    pub async fn set_cookies(&self, cookies: &[Cookie]) -> Result<()> {
        for (n, cookie) in cookies.iter().enumerate() {
            cookie.check(n + 1)?;
        }
        let mut refused = put(self.conn(), self.context().await?.as_deref(), cookies).await?;
        // Chrome drops some without a word, as those of a domain that is none.
        if refused.is_empty()
            && let Ok(there) = self.cookies().await
        {
            let now = SystemTime::UNIX_EPOCH.elapsed().unwrap_or_default();
            let missing = cookies.iter().enumerate().filter(|(_, cookie)| {
                let over = cookie.expires > 0.0 && cookie.expires <= now.as_secs_f64();
                !over && !there.iter().any(|other| other.is_at(cookie))
            });
            refused.extend(missing.map(|(n, _)| n + 1));
        }
        if let Some(first) = refused.first() {
            fail!(
                Argument,
                "the browser refused cookie {first}{}: check its domain, path, secure and sameSite; the others are set",
                match refused.len() {
                    1 => String::new(),
                    n => format!(" and {} more", n - 1),
                }
            );
        }
        Ok(())
    }

    /// Deletes these cookies: what counts is name, domain, path and partition key.
    pub async fn delete_cookies(&self, cookies: &[Cookie]) -> Result<()> {
        for cookie in cookies {
            let mut params = json!({
                "name": cookie.name,
                "domain": cookie.domain,
                "path": cookie.path,
            });
            if let Some(key) = &cookie.partition_key {
                params["partitionKey"] = json!(key);
            }
            self.session()
                .tell("Network.deleteCookies", params)
                .await
                .map_err(|e| said(&e, "the browser did not delete a cookie"))?;
        }
        Ok(())
    }

    /// Deletes every cookie of the session.
    pub async fn clear_cookies(&self) -> Result<()> {
        let context = self.context().await?;
        self.conn()
            .browser()
            .tell(
                "Storage.clearCookies",
                with_context(context.as_deref(), json!({})),
            )
            .await
            .map_err(|e| said(&e, "the browser did not clear its cookies"))
    }

    /// The localStorage of the page's own origin, `None` when it has none.
    pub async fn local_storage(&self) -> Result<Option<Origin>> {
        self.no_dialog()?;
        let world = self.world("storage");
        world
            .eval(self.session(), "", READ)
            .await
            .map_err(|e| Error::new(e.kind, "the page's localStorage could not be read"))
    }

    /// Gives the tab localStorage: at once where the page is of the origin, and otherwise written once into
    /// its next page of that origin, before the page's own scripts. What was given before and not used goes.
    pub async fn put_local_storage(&self, origins: &[Origin]) -> Result<()> {
        for origin in origins {
            check_origin(&origin.origin)?;
        }
        self.no_dialog()?;
        let unused = std::mem::take(&mut self.parts().storage.lock().waiting);
        for script in unused.values() {
            drop_script(self.session(), script).await;
        }
        let world = self.world("storage");
        for origin in origins.iter().filter(|o| !o.local_storage.is_empty()) {
            let source = write(origin);
            let written: bool = world.eval(self.session(), "", &source).await.map_err(|e| {
                Error::new(e.kind, "localStorage could not be written into the page")
            })?;
            if written {
                continue;
            }
            let script = prepare(self, origin).await?;
            let known = self
                .parts()
                .storage
                .lock()
                .waiting
                .insert(origin.origin.clone(), script);
            if let Some(twice) = known {
                drop_script(self.session(), &twice).await;
            }
        }
        Ok(())
    }
}

const READ: &str = "(() => {
  try {
    if (!/^https?:$/.test(location.protocol)) return null
    const items = []
    for (let i = 0; i < localStorage.length; i++) {
      const name = localStorage.key(i)
      items.push({name, value: localStorage.getItem(name)})
    }
    return {origin: location.origin, localStorage: items}
  } catch { return null }
})()";

/// Has the tab write an origin's values into its next document of it; the answer is the script's id.
async fn prepare(page: &Page, origin: &Origin) -> Result<String> {
    #[derive(Deserialize)]
    struct Added {
        identifier: String,
    }
    // In our world, where the page's scripts do not see it.
    let added: Added = page
        .session()
        .call(
            "Page.addScriptToEvaluateOnNewDocument",
            json!({"source": write(origin), "worldName": NAME}),
        )
        .await
        .map_err(|e| said(&e, "localStorage could not be prepared for the tab"))?;
    Ok(added.identifier)
}

/// The script that writes an origin's values into the main frame, and says whether it did.
fn write(origin: &Origin) -> String {
    let items: Vec<[&str; 2]> = origin
        .local_storage
        .iter()
        .map(|pair| [pair.name.as_str(), pair.value.as_str()])
        .collect();
    format!(
        "((origin, items) => {{
  if (window !== window.top || location.origin !== origin) return false
  try {{
    for (const [name, value] of items) localStorage.setItem(name, value)
    return true
  }} catch {{ return false }}
}})({}, {})",
        json!(origin.origin),
        json!(items)
    )
}

#[cfg(test)]
mod tests;
