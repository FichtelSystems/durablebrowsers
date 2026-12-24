//! What an action that reached the page led to.

use std::future::Future;

use tokio::time::Instant;

use super::Act;
use crate::error::fail;
use crate::{Error, Kind, Page, Result};

impl Act {
    /// Runs what already reached the page. A dialog that it opens, or a tab that it closes, is its effect:
    /// false says that the rest of the action is moot.
    pub(crate) async fn landed(
        page: &Page,
        end: Instant,
        work: impl Future<Output = Result<()>>,
    ) -> Result<bool> {
        let done = tokio::select! {
            biased;
            done = tokio::time::timeout_at(end, page.unless_dialog(work)) => done,
            () = page.gone() => return Ok(false),
        };
        match done {
            Ok(Err(e)) if e.kind == Kind::Dialog => Ok(false),
            Ok(done) => match done? {
                Err(e) if e.kind == Kind::Ended && !page.conn().is_closed() => Ok(false),
                done => done.map(|()| true),
            },
            Err(_) => fail!(
                TimedOut,
                "it reached the page, which has not answered since: its script is busy. Wait with browser_wait and look again before you repeat it"
            ),
        }
    }

    /// Reads what an action that landed made of the page. `None` when the action itself took away what is
    /// read: it loaded another page, opened a dialog or closed the tab.
    pub(crate) async fn read_back<T>(
        &self,
        read: impl Future<Output = Result<T>>,
    ) -> Result<Option<T>> {
        let mut got = None;
        let work = async {
            got = Some(read.await?);
            Ok(())
        };
        match Act::landed(&self.page, self.landing(), work).await {
            Err(e) if e.kind == Kind::Browser => Ok(None),
            done => done.map(|_| got),
        }
    }
}

pub(crate) fn tab_gone() -> Error {
    Error::new(
        Kind::Ended,
        "the tab closed while the call ran: browser_tabs lists the ones that are open",
    )
}
