use serde::{Deserialize, Serialize};
use serde_json::json;

use crate::error::fail;
use crate::{Page, Result};

/// The size of a page and what makes it a device's.
#[derive(Clone, Debug, PartialEq, Serialize, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Viewport {
    /// In CSS pixels.
    pub width: u32,
    pub height: u32,
    #[serde(default = "one")]
    pub scale: f64,
    #[serde(default)]
    pub touch: bool,
    /// Laid out as a phone does.
    #[serde(default)]
    pub mobile: bool,
    /// Empty: the browser's own.
    #[serde(default)]
    pub user_agent: String,
}

fn one() -> f64 {
    1.0
}

/// A desktop wide enough for a site's widest layout.
impl Default for Viewport {
    fn default() -> Viewport {
        Viewport {
            width: 1440,
            height: 900,
            scale: 1.0,
            touch: false,
            mobile: false,
            user_agent: String::new(),
        }
    }
}

/// Chrome draws no picture with a longer side.
pub(crate) const MAX_PIXELS: f64 = 16384.0;

impl Viewport {
    pub fn check(&self) -> Result<()> {
        if !(100..=8000).contains(&self.width) || !(100..=8000).contains(&self.height) {
            fail!(Argument, "width and height are 100 to 8000 pixels");
        }
        if !(0.5..=5.0).contains(&self.scale) {
            fail!(Argument, "scale is 0.5 to 5");
        }
        if f64::from(self.width.max(self.height)) * self.scale > MAX_PIXELS {
            fail!(
                Argument,
                "width and height times scale are at most {MAX_PIXELS} pixels"
            );
        }
        Ok(())
    }
}

impl Page {
    /// The size the page was given last.
    pub fn viewport(&self) -> Viewport {
        self.0.view.lock().clone()
    }

    /// Makes the page this size, and keeps it.
    pub async fn set_viewport(&self, view: &Viewport) -> Result<()> {
        view.check()?;
        self.show_at(view).await?;
        *self.0.view.lock() = view.clone();
        Ok(())
    }

    /// Shows the page at a size for a moment: the page's own stays what it was.
    pub(crate) async fn show_at(&self, view: &Viewport) -> Result<()> {
        let session = self.session();
        let mut touch = json!({"enabled": view.touch});
        if view.touch {
            touch["maxTouchPoints"] = 5.into();
        }
        session
            .tell(
                "Emulation.setDeviceMetricsOverride",
                json!({
                    "width": view.width,
                    "height": view.height,
                    "deviceScaleFactor": view.scale,
                    "mobile": view.mobile,
                }),
            )
            .await?;
        session
            .tell("Emulation.setTouchEmulationEnabled", touch)
            .await?;
        // An empty one takes the override away.
        session
            .tell(
                "Emulation.setUserAgentOverride",
                json!({"userAgent": view.user_agent}),
            )
            .await?;
        Ok(())
    }
}
