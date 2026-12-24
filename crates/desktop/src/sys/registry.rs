//! The registry of this person (`HKEY_CURRENT_USER`), values as they are, whatever their type.

use windows_registry::{CURRENT_USER, Type};

use crate::setup::Value;

/// `ERROR_FILE_NOT_FOUND`, as an HRESULT.
const NOT_FOUND: i32 = 0x8007_0002_u32 as i32;

fn words(key: &str, e: &dyn std::fmt::Display) -> String {
    format!("the registry, {key}: {e}")
}

/// `None` in place of what is not there.
fn there<T>(key: &str, done: windows_registry::Result<T>) -> Result<Option<T>, String> {
    match done {
        Ok(done) => Ok(Some(done)),
        Err(e) if e.code().0 == NOT_FOUND => Ok(None),
        Err(e) => Err(words(key, &e)),
    }
}

pub(crate) fn values(key: &str) -> Result<Option<Vec<Value>>, String> {
    let Some(open) = there(key, CURRENT_USER.open(key))? else {
        return Ok(None);
    };
    let values = open.values().map_err(|e| words(key, &e))?;
    let values = values.map(|(name, value)| Value {
        name,
        kind: value.ty().into(),
        data: value.to_vec(),
    });
    Ok(Some(values.collect()))
}

pub(crate) fn set(key: &str, value: &Value) -> Result<(), String> {
    CURRENT_USER
        .create(key)
        .and_then(|open| open.set_bytes(&value.name, Type::from(value.kind), &value.data))
        .map_err(|e| words(key, &e))
}

pub(crate) fn unset(key: &str, name: &str) -> Result<(), String> {
    let Some(open) = there(key, CURRENT_USER.options().read().write().open(key))? else {
        return Ok(());
    };
    there(key, open.remove_value(name)).map(drop)
}

pub(crate) fn remove_key(key: &str) -> Result<(), String> {
    there(key, CURRENT_USER.remove_tree(key)).map(drop)
}
