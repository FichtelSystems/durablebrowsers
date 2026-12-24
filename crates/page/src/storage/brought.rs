//! localStorage that a session brings along from the browser before: each origin's goes into the first page of
//! it that any of the tabs loads, and is over then for all of them.

use std::sync::Arc;

use super::logins::{Origin, check_origin};
use super::{drop_script, prepare, write};
use crate::{Page, Tabs};

/// The origins that no tab has loaded yet.
pub(crate) type Waiting = Vec<Arc<Origin>>;

impl Tabs {
    /// Has every tab, and each one that opens later, write this before the scripts of a page that needs it.
    pub async fn bring_local_storage(&self, origins: Vec<Origin>) {
        *self.0.brought.lock() = origins
            .into_iter()
            .filter(|o| !o.local_storage.is_empty() && check_origin(&o.origin).is_ok())
            .map(Arc::new)
            .collect();
        let pages = self.pages();
        futures::future::join_all(pages.iter().map(|page| self.bring_into(page))).await;
    }

    /// Prepares a tab for what still waits. Not to be given up halfway: a script that nobody knows of would
    /// write old values with every load.
    pub(crate) async fn bring_into(&self, page: &Page) {
        let waiting = self.0.brought.lock().clone();
        if waiting.is_empty() || page.dialog().is_some() {
            return;
        }
        let world = page.world("storage");
        let shown = world.eval::<String>(page.session(), "", "location.origin");
        let shown = shown.await.unwrap_or_default();
        let bring = waiting.iter().map(async |origin| {
            // A pop-up may show it already.
            if origin.origin == shown
                && let Ok(true) = world.eval(page.session(), "", &write(origin)).await
            {
                self.arrived(&origin.origin);
                return;
            }
            let script = match prepare(page, origin).await {
                Ok(script) => script,
                Err(e) => return tracing::warn!("{e}"),
            };
            let name = &origin.origin;
            let mut state = page.parts().storage.lock();
            state.brought.insert(name.clone(), script);
            drop(state);
            // Another tab may have loaded it meanwhile.
            if !self.0.brought.lock().iter().any(|o| o.origin == *name) {
                forget(page, name);
            }
        });
        futures::future::join_all(bring).await;
    }

    /// A page of the origin is there: from now on what it has is newer.
    pub(super) fn arrived(&self, origin: &str) {
        {
            let mut waiting = self.0.brought.lock();
            let before = waiting.len();
            waiting.retain(|o| o.origin != origin);
            if waiting.len() == before {
                return;
            }
        }
        for page in self.pages() {
            forget(&page, origin);
        }
    }
}

fn forget(page: &Page, origin: &str) {
    let script = page.parts().storage.lock().brought.remove(origin);
    if let Some(script) = script {
        let session = page.session().clone();
        tokio::spawn(async move { drop_script(&session, &script).await });
    }
}
