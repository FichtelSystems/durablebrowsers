//! A page whose script never ends: it answers nothing, and no call gets on with it.

use std::time::Duration;

use serde::de::IgnoredAny;
use serde_json::json;

use crate::error::fail;
use crate::{Page, Result};

/// How long a page that is left may take to say that it is there.
const LEFT: Duration = Duration::from_millis(if cfg!(test) { 500 } else { 2000 });
/// How long a page may take to answer after its script was stopped.
const FREED: Duration = Duration::from_secs(3);

impl Page {
    /// Whether the page answers nothing for so long. One that is stopped in a dialog waits for its answer,
    /// and does not count.
    pub async fn hangs(&self, limit: Duration) -> bool {
        let ask = json!({"expression": "1", "returnByValue": true});
        let ask = self
            .session()
            .call_within::<IgnoredAny>(limit, "Runtime.evaluate", ask);
        let silent = matches!(
            self.unless_dialog(ask).await,
            Ok(Err(cdp::Error::NoAnswer { .. }))
        );
        silent && self.dialog().is_none() && !self.is_gone()
    }

    /// Stops the script that runs. False when the page does not answer then either.
    pub async fn stop_script(&self) -> bool {
        // Chrome takes this one while a script runs.
        let stop =
            self.session()
                .call_within::<IgnoredAny>(FREED, "Runtime.terminateExecution", ());
        let _ = stop.await;
        !self.hangs(FREED).await
    }

    /// Makes sure that the page that is left does not hang: it would take the next one of its site along.
    pub(crate) async fn freed(&self) -> Result<()> {
        if self.hangs(LEFT).await && !self.stop_script().await {
            self.crash().await;
            fail!(Ended, "the page that was open hung and was ended");
        }
        Ok(())
    }

    /// Ends the page's process: the last way out of a page that hangs. Its tab is lost with it.
    pub async fn crash(&self) {
        let _ = self
            .session()
            .call_within::<IgnoredAny>(FREED, "Page.crash", ())
            .await;
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::testing::site;
    use cdp::fake::Reply;

    #[tokio::test]
    async fn a_page_hangs_when_it_does_not_answer_and_no_dialog_holds_it() {
        let site = site().await;
        let moment = Duration::from_millis(50);
        assert!(!site.page.hangs(moment).await);
        site.fake.on("Runtime.evaluate", |_| Reply::Nothing);
        assert!(site.page.hangs(moment).await);
        site.emit(
            "Page.javascriptDialogOpening",
            json!({"type": "alert", "message": "Hello", "url": "https://a.example/"}),
        );
        site.settled().await;
        assert!(!site.page.hangs(moment).await);
    }
}
