//! Waiting until a page is ready to be looked at: its fonts are there and the pictures in the view are
//! decoded, not longer than a moment.

use std::time::Duration;

use serde::Deserialize;

use crate::Page;

/// How long a picture waits for fonts and pictures.
const READY: Duration = Duration::from_secs(1);

/// `whole`: every picture of the page counts, and one that waits for being scrolled to is loaded now.
/// A hidden page draws no frames, so there none is waited for.
const LOOK: &str = r"(async (whole, limit) => {
    const seen = e => {
        const b = e.getBoundingClientRect()
        return b.width > 0 && b.height > 0 && b.bottom > 0 && b.right > 0 && b.top < innerHeight && b.left < innerWidth
    }
    const images = [...document.images].filter(i => (i.currentSrc || i.src) && (whole || seen(i))).slice(0, 200)
    const lazy = whole ? images.filter(i => i.loading === 'lazy') : []
    for (const i of lazy) i.loading = 'eager'
    let fonts = document.fonts.status === 'loading', left = images.length
    const all = Promise.all([
        document.fonts.ready.then(() => { fonts = false }),
        ...images.map(i => i.decode().catch(() => {}).then(() => { left-- })),
    ])
    const wait = ms => new Promise(r => setTimeout(r, ms))
    await Promise.race([all, wait(limit)])
    for (const i of lazy) i.loading = 'lazy'
    const late = {fonts, images: left}
    if (!document.hidden) {
        const frame = () => new Promise(r => requestAnimationFrame(r))
        await Promise.race([frame().then(frame), wait(250)])
    }
    return late
})";

#[derive(Deserialize)]
struct Late {
    fonts: bool,
    images: usize,
}

impl Page {
    /// Waits until the view, or the whole page, can be pictured. The answer says what was not there in time.
    pub(crate) async fn ready_to_look(&self, whole: bool) -> Option<String> {
        let world = self.world("ready");
        let script = format!("{LOOK}({whole}, {})", READY.as_millis());
        let look = world.eval::<Late>(self.session(), "", &script);
        let late = match tokio::time::timeout(READY * 2, look).await {
            Ok(Ok(late)) => late,
            // A document that cannot be asked (a PDF, one that is just replaced) is pictured as it is.
            Ok(Err(_)) => return None,
            Err(_) => {
                return Some(
                    "the page is busy and did not say that it is ready: it may look different in a moment"
                        .into(),
                );
            }
        };
        let what = match (late.fonts, late.images) {
            (false, 0) => return None,
            (true, 0) => "fonts were".to_string(),
            (false, 1) => "1 picture was".to_string(),
            (false, n) => format!("{n} pictures were"),
            (true, n) => format!("fonts and {n} pictures were"),
        };
        Some(format!("{what} still loading after {} s", READY.as_secs()))
    }
}
