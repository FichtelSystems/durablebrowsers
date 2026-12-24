pub type Result<T> = std::result::Result<T, Error>;

#[derive(Debug, Clone, PartialEq, Eq, thiserror::Error)]
pub enum Error {
    #[error("there is no such {0}")]
    NotFound(&'static str),
    #[error("the profile has an open session")]
    ProfileInUse,
    #[error("the name is taken")]
    NameTaken,
    #[error("the key is not valid")]
    BadKey,
    #[error("the key was revoked")]
    Revoked,
    #[error("{0}")]
    Invalid(String),
    #[error(
        "browsers.db is of version {found} and this durablebrowsers knows {known}: it is older than the data"
    )]
    Newer { found: i64, known: i64 },
    #[error("nothing was taken over from durablebrowsers 1.x: {0}")]
    Import(String),
    #[error("database: {0}")]
    Database(String),
}

impl From<rusqlite::Error> for Error {
    fn from(e: rusqlite::Error) -> Self {
        match taken(&e) {
            Some("sessions.profile") => Error::ProfileInUse,
            Some("sessions.name" | "profiles.name") => Error::NameTaken,
            _ => Error::Database(e.to_string()),
        }
    }
}

/// The column whose unique index refused a row: "sessions.id".
pub(crate) fn taken(e: &rusqlite::Error) -> Option<&str> {
    match e {
        rusqlite::Error::SqliteFailure(_, Some(said)) => {
            said.strip_prefix("UNIQUE constraint failed: ")
        }
        _ => None,
    }
}

/// `NotFound` for a statement that changed no row.
pub(crate) fn changed(rows: usize, what: &'static str) -> Result<()> {
    if rows == 0 {
        return Err(Error::NotFound(what));
    }
    Ok(())
}
