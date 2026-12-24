use std::fmt;

use zeroize::Zeroizing;

/// A text that is secret: overwritten when it is dropped, and shown by nothing.
pub struct Text(Zeroizing<String>);

impl Text {
    /// The text itself, for the one place that types it.
    pub fn expose(&self) -> &str {
        &self.0
    }
}

impl From<String> for Text {
    fn from(text: String) -> Text {
        Text(Zeroizing::new(text))
    }
}

impl From<&str> for Text {
    fn from(text: &str) -> Text {
        text.to_owned().into()
    }
}

impl fmt::Debug for Text {
    fn fmt(&self, f: &mut fmt::Formatter) -> fmt::Result {
        f.write_str("Text(hidden)")
    }
}
