/// What went wrong, sorted so that failures can be counted and a caller can decide without reading text.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
pub enum Kind {
    /// A ref of a page that is gone, or of another tab.
    StaleRef,
    /// Something lies over the element.
    Covered,
    Hidden,
    Disabled,
    Moving,
    /// What was waited for did not come in time.
    TimedOut,
    /// What was asked for is not there: a text, a tab, a file.
    NotFound,
    /// A rule does not allow it: an address, a file.
    Refused,
    /// A dialog of the page is open and holds everything else.
    Dialog,
    /// No browser is free.
    Busy,
    /// The session or its tab ended while the call ran.
    Ended,
    /// The browser failed or hangs.
    Browser,
    /// The call's own arguments cannot be right.
    Argument,
    /// The agent's script threw.
    Script,
}

impl Kind {
    pub fn as_str(self) -> &'static str {
        match self {
            Kind::StaleRef => "stale ref",
            Kind::Covered => "covered",
            Kind::Hidden => "hidden",
            Kind::Disabled => "disabled",
            Kind::Moving => "moving",
            Kind::TimedOut => "timed out",
            Kind::NotFound => "not found",
            Kind::Refused => "refused",
            Kind::Dialog => "dialog",
            Kind::Busy => "busy",
            Kind::Ended => "ended",
            Kind::Browser => "browser",
            Kind::Argument => "argument",
            Kind::Script => "script",
        }
    }
}

/// Why a call did not do what it was asked, in words for the agent: what is wrong, and the call that helps.
#[derive(Clone, Debug, thiserror::Error)]
#[error("{text}")]
pub struct Error {
    pub kind: Kind,
    pub text: String,
}

pub type Result<T> = std::result::Result<T, Error>;

impl Error {
    pub fn new(kind: Kind, text: impl Into<String>) -> Error {
        Error {
            kind,
            text: text.into(),
        }
    }

    /// The same with what was being done in front.
    pub fn during(self, what: &str) -> Error {
        Error {
            text: format!("{what}: {}", self.text),
            ..self
        }
    }
}

impl From<cdp::Error> for Error {
    fn from(e: cdp::Error) -> Error {
        let kind = match &e {
            cdp::Error::Closed => Kind::Ended,
            _ if e.is_lost() => Kind::Ended,
            _ => Kind::Browser,
        };
        Error::new(kind, e.to_string())
    }
}

/// `fail!(Hidden, "{what} is not visible")`: returns the error.
macro_rules! fail {
    ($kind:ident, $($text:tt)*) => {
        return Err($crate::error::Error::new($crate::error::Kind::$kind, format!($($text)*)))
    };
}
pub(crate) use fail;
