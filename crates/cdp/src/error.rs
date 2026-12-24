/// Why a call has no result.
#[derive(Debug, Clone, thiserror::Error)]
pub enum Error {
    #[error("the browser's connection closed")]
    Closed,
    #[error("the browser did not answer {method}")]
    NoAnswer { method: String },
    #[error("{method}: {message}{}", .data.as_ref().map(|d| format!(" ({d})")).unwrap_or_default())]
    Protocol {
        method: String,
        code: i64,
        message: String,
        data: Option<String>,
    },
    /// The parameters or the answer are not what the caller's types say.
    #[error("{method}: {reason}")]
    Shape { method: String, reason: String },
}

impl Error {
    /// The browser refused the call, with a message that contains `text`.
    pub fn says(&self, text: &str) -> bool {
        matches!(self, Error::Protocol { message, data, .. }
            if message.contains(text) || data.as_ref().is_some_and(|d| d.contains(text)))
    }

    /// The browser or its tab is gone, or hangs: another call will not do better.
    pub fn is_lost(&self) -> bool {
        matches!(self, Error::Closed | Error::NoAnswer { .. })
            || self.says("Session with given id not found")
            || self.says("Target closed")
    }
}
