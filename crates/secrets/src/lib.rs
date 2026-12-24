//! The secrets a person stores so that an agent can fill them into a login without reading them: sealed in
//! the store, and handed out only for a field on one of their sites.
//!
//! Nothing here logs. Names and sites are no secrets; values and seeds are in no error, list or `Debug`.

mod code;
mod error;
mod seal;
mod sites;
#[cfg(test)]
mod tests;
mod text;

use std::path::{Path, PathBuf};
use std::sync::Arc;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

use serde::{Deserialize, Serialize};
use store::Store;
use zeroize::Zeroizing;

pub use error::{Error, Result};
pub use text::Text;

use code::Code;
use seal::Part;

/// A one-time code with less than this left is waited out.
const TOO_SHORT: Duration = Duration::from_secs(2);

#[derive(Clone)]
pub struct Secrets {
    store: Arc<Store>,
    data: PathBuf,
    /// The time since 1970.
    clock: Arc<dyn Fn() -> Duration + Send + Sync>,
}

/// What a `set` changes; `None` leaves a part as it is, an empty text takes it away.
#[derive(Debug, Default)]
pub struct Change {
    pub sites: Option<Vec<String>>,
    pub value: Option<Text>,
    /// The seed of one-time codes: base32, or an `otpauth://totp/` address.
    pub code: Option<Text>,
    pub kind: Option<ValueKind>,
}

/// What may be told of a secret.
#[derive(Debug, Clone, PartialEq, Eq, Serialize)]
pub struct Info {
    pub name: String,
    pub sites: Vec<String>,
    pub kind: ValueKind,
    pub has_value: bool,
    pub has_code: bool,
    /// Milliseconds since 1970, as `used`, which is 0 for never.
    pub created: i64,
    pub used: i64,
}

#[derive(Debug, Clone, Copy, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(rename_all = "lowercase")]
pub enum ValueKind {
    /// Goes only into a password field.
    #[default]
    Password,
    /// May be read on the screen, as a user name.
    Text,
}

/// What a fill types.
#[derive(Debug)]
pub struct Given {
    pub text: Text,
    pub kind: GivenKind,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum GivenKind {
    Password,
    Text,
    /// A one-time code.
    Code,
}

impl Secrets {
    /// `data` is the data folder. Nothing is read or made there before it is needed.
    pub fn new(store: Arc<Store>, data: &Path) -> Secrets {
        let clock = || SystemTime::now().duration_since(UNIX_EPOCH);
        Secrets {
            store,
            data: data.to_owned(),
            clock: Arc::new(move || clock().unwrap_or_default()),
        }
    }

    /// Makes a secret, or changes the one of that name; `true` when it is new. A new one needs its sites,
    /// and a value, a seed or both.
    pub fn set(&self, name: &str, change: Change) -> Result<(Info, bool)> {
        if !is_name(name) {
            return Err(Error::Name);
        }
        let value = change.value.as_ref().map(read_value).transpose()?;
        let code = change.code.as_ref().map(read_code).transpose()?;
        // What is put in is sealed further down.
        let unsealed = |part: Option<bool>| part.map(|there| there.then(Vec::new));
        let mut edit = Edit {
            name: name.to_owned(),
            sites: change.sites.as_deref().map(sites::read_all).transpose()?,
            kind: change.kind,
            value: unsealed(value.map(|v| v.is_some())),
            code: unsealed(code.as_ref().map(Option::is_some)),
        };
        // Tried first, so that a change that is refused makes no key.
        edit.of(self.store.secret(name)?.as_ref())?;
        if let Some(Some(plain)) = value {
            let sealed = seal::seal(&self.data, name, Part::Value, plain.as_bytes())?;
            edit.value = Some(Some(sealed));
        }
        if let Some(Some(plain)) = code {
            let sealed = seal::seal(&self.data, name, Part::Code, &plain)?;
            edit.code = Some(Some(sealed));
        }
        let (row, new) = self.store.change_secret(name, move |old| edit.of(old))??;
        Ok((info(row), new))
    }

    /// Every secret, by name.
    pub fn list(&self) -> Result<Vec<Info>> {
        Ok(self.store.secrets()?.into_iter().map(info).collect())
    }

    pub fn remove(&self, name: &str) -> Result<()> {
        match self.store.delete_secret(name) {
            Err(store::Error::NotFound(_)) => Err(self.no_such()),
            done => Ok(done?),
        }
    }

    /// What a fill types: the value, or with `code` the one-time code of now. `origin` is the one of the
    /// field's own frame, and is refused when it is not one of the secret's sites.
    pub async fn give(&self, name: &str, code: bool, origin: &str) -> Result<Given> {
        let Some(row) = self.store.secret(name)? else {
            return Err(self.no_such());
        };
        sites::permit(&row.name, &row.sites, origin)?;
        if code {
            let plain = self.open(&row, Part::Code)?;
            let code = Code::from_bytes(&plain).ok_or(Error::Sealed(row.name))?;
            return Ok(Given {
                text: self.code_of_now(&code).await,
                kind: GivenKind::Code,
            });
        }
        let plain = self.open(&row, Part::Value)?;
        let kind = match value_kind(&row) {
            ValueKind::Password => GivenKind::Password,
            ValueKind::Text => GivenKind::Text,
        };
        let text = std::str::from_utf8(&plain).map_err(|_| Error::Sealed(row.name))?;
        Ok(Given {
            text: text.into(),
            kind,
        })
    }

    /// What [`give`](Secrets::give) would hand out, without opening it.
    pub fn kind(&self, name: &str, code: bool) -> Result<GivenKind> {
        let Some(row) = self.store.secret(name)? else {
            return Err(self.no_such());
        };
        match (code, value_kind(&row)) {
            (true, _) if row.code.is_none() => Err(Error::NoCode(row.name)),
            (true, _) => Ok(GivenKind::Code),
            _ if row.value.is_none() => Err(Error::NoValue(row.name)),
            (false, ValueKind::Password) => Ok(GivenKind::Password),
            (false, ValueKind::Text) => Ok(GivenKind::Text),
        }
    }

    /// The values of these secrets, for whoever has to keep them out of what is shown. Of one that is gone
    /// or cannot be opened there is none.
    pub fn values(&self, names: &[String]) -> Vec<(Text, ValueKind)> {
        let value = |name: &String| {
            let row = self.store.secret(name).ok()??;
            let plain = self.open(&row, Part::Value).ok()?;
            Some((std::str::from_utf8(&plain).ok()?.into(), value_kind(&row)))
        };
        names.iter().filter_map(value).collect()
    }

    /// Notes that a secret went into a field.
    pub fn used(&self, name: &str) {
        self.store.secret_used(name);
    }

    async fn code_of_now(&self, code: &Code) -> Text {
        let mut now = (self.clock)();
        let left = code.left(now);
        if left < TOO_SHORT {
            tokio::time::sleep(left).await;
            // The clock may stand a little before the time that was slept to.
            now = (self.clock)().max(now + left);
        }
        code.at(now)
    }

    fn open(&self, row: &store::Secret, part: Part) -> Result<Zeroizing<Vec<u8>>> {
        let name = || row.name.clone();
        let sealed = match part {
            Part::Value => row.value.as_ref().ok_or_else(|| Error::NoValue(name()))?,
            Part::Code => row.code.as_ref().ok_or_else(|| Error::NoCode(name()))?,
        };
        if row.seal != seal::MARK {
            return Err(Error::Sealed(name()));
        }
        seal::open(&self.data, &row.name, part, sealed)?.ok_or_else(|| Error::Sealed(name()))
    }

    fn no_such(&self) -> Error {
        match self.store.secrets() {
            Ok(all) => Error::NoSuch(all.into_iter().map(|s| s.name).collect()),
            Err(e) => e.into(),
        }
    }
}

/// A change with its parts sealed. Of these `Some(None)` takes the part away.
struct Edit {
    name: String,
    sites: Option<Vec<String>>,
    kind: Option<ValueKind>,
    value: Option<Option<Vec<u8>>>,
    code: Option<Option<Vec<u8>>>,
}

impl Edit {
    /// The secret after the change.
    fn of(&self, old: Option<&store::Secret>) -> Result<store::Secret> {
        let mut row = old.cloned().unwrap_or_default();
        match &self.sites {
            Some(sites) => row.sites.clone_from(sites),
            None if old.is_none() => return Err(Error::Sites),
            None => {}
        }
        let kind = self.kind.unwrap_or_else(|| value_kind(&row));
        row.kind = match kind {
            ValueKind::Password => "password".into(),
            ValueKind::Text => "text".into(),
        };
        // What another system sealed can never be opened beside what this one seals.
        let puts = [&self.value, &self.code]
            .iter()
            .any(|part| matches!(part, Some(Some(_))));
        if puts && row.seal != seal::MARK {
            (row.value, row.code) = (None, None);
            row.seal = seal::MARK.into();
        }
        if let Some(value) = &self.value {
            row.value.clone_from(value);
        }
        if let Some(code) = &self.code {
            row.code.clone_from(code);
        }
        match (&row.value, &row.code, old) {
            (None, None, None) => Err(Error::Nothing),
            (None, None, Some(_)) => Err(Error::NothingLeft(self.name.clone())),
            _ => Ok(row),
        }
    }
}

/// Anything but a text is held as a password, which goes into fewer fields.
fn value_kind(row: &store::Secret) -> ValueKind {
    match row.kind.as_str() {
        "text" => ValueKind::Text,
        _ => ValueKind::Password,
    }
}

fn info(row: store::Secret) -> Info {
    Info {
        kind: value_kind(&row),
        name: row.name,
        sites: row.sites,
        has_value: row.value.is_some(),
        has_code: row.code.is_some(),
        created: row.created,
        used: row.used,
    }
}

fn is_name(name: &str) -> bool {
    name.len() <= 60
        && name.starts_with(|c: char| c.is_ascii_alphanumeric())
        && name
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b"_.-".contains(&b))
}

/// `None` for an empty one. The least is in characters: a page masks nothing shorter.
fn read_value(value: &Text) -> Result<Option<&str>> {
    let text = value.expose();
    if text.is_empty() {
        return Ok(None);
    }
    if text.chars().count() < 4 {
        return Err(Error::Value("it has at least 4 characters"));
    }
    if text.len() > 4096 {
        return Err(Error::Value("it has at most 4096 bytes"));
    }
    if text.contains(char::is_control) {
        return Err(Error::Value(
            "it holds a control character (a line break, a tab), and is typed into one field",
        ));
    }
    Ok(Some(text))
}

fn read_code(code: &Text) -> Result<Option<Zeroizing<Vec<u8>>>> {
    if code.expose().is_empty() {
        return Ok(None);
    }
    let code = Code::read(code.expose()).map_err(Error::Code)?;
    Ok(Some(code.to_bytes()))
}
