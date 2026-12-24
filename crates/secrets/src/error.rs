pub type Result<T> = std::result::Result<T, Error>;

/// Sentences for whoever asked. None repeats what came in: a value may have been typed in any place.
#[derive(Debug, Clone, PartialEq, Eq, thiserror::Error)]
pub enum Error {
    #[error(
        "a secret's name has 1 to 60 letters, digits, '.', '_' or '-', and starts with a letter or a digit"
    )]
    Name,
    /// With the names there are.
    #[error("{}", no_such(.0))]
    NoSuch(Vec<String>),
    #[error(
        "a secret needs 1 to 20 sites it may be filled on: \"example.com\", \"*.example.com\" for every host \
         below it, or \"example.com:8443\""
    )]
    Sites,
    #[error("site {n} of the secret is not right: {why}")]
    Site { n: usize, why: &'static str },
    #[error("the value is not right: {0}")]
    Value(&'static str),
    #[error("the seed of the one-time codes is not right: {0}")]
    Code(&'static str),
    #[error("a new secret holds a value, a seed of one-time codes, or both")]
    Nothing,
    #[error("nothing would be left of the secret {0}: `durablebrowsers secret rm {0}` removes it")]
    NothingLeft(String),
    #[error("the secret {0} holds no value, only one-time codes: fill it with code: true")]
    NoValue(String),
    #[error(
        "the secret {0} holds no seed of one-time codes: fill its value, without code; the owner adds a seed \
         with `durablebrowsers secret set {0} --code`"
    )]
    NoCode(String),
    #[error(
        "the secret {name} does not belong to this field's site. It goes only to {}: open one of these, or \
         fill another secret; the owner stores one with `durablebrowsers secret set NAME --site HOST`",
        .sites.join(", ")
    )]
    Elsewhere { name: String, sites: Vec<String> },
    #[error(
        "a secret goes only into a page over https, or over http from this computer (localhost): open the \
         page with https://"
    )]
    Insecure,
    #[error(
        "the field's frame has no web origin (it is sandboxed, or a data: or file: page), so no secret goes \
         into it: open the login page itself in a tab"
    )]
    NoOrigin,
    #[error(
        "the secret {0} cannot be opened: it was sealed by another user, on another computer or with another \
         key, or its data was changed. `durablebrowsers secret set {0}` stores it anew"
    )]
    Sealed(String),
    /// The key file or the system's sealing.
    #[error("{0}")]
    Key(String),
    #[error(transparent)]
    Store(#[from] store::Error),
}

fn no_such(names: &[String]) -> String {
    const SHOWN: usize = 30;
    if names.is_empty() {
        return "there is no secret yet: the owner stores one with `durablebrowsers secret set NAME --site HOST`"
            .into();
    }
    let more = match names.len().saturating_sub(SHOWN) {
        0 => String::new(),
        more => format!(" and {more} more (`durablebrowsers secret ls`)"),
    };
    let shown = names[..names.len().min(SHOWN)].join(", ");
    format!(
        "there is no secret of that name. There are: {shown}{more}. The owner stores another one with \
         `durablebrowsers secret set NAME --site HOST`"
    )
}
