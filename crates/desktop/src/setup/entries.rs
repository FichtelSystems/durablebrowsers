//! What an installation writes outside its folder: the logon entry and PATH. The Start menu's entry and the
//! one under "Installed apps" are written by the installer's script.

use std::path::Path;

use super::system::{System, Value};
use crate::names::{APP, Names, RUN_KEY, same_path};

/// The person switched the entry off, or never had a choice: an update leaves it as it is.
pub(crate) fn write(system: &dyn System, names: &Names, programs: &Path) -> Result<(), String> {
    let line = format!("\"{}\" --hidden", programs.join(APP).display());
    system.set(RUN_KEY, &Value::text(&names.product, Value::TEXT, &line))?;
    let key = names.environment_key();
    let (path, kind) = path(system, &key)?;
    if let Some(longer) = path_with(&path, programs) {
        system.set(&key, &Value::text("Path", kind, &longer))?;
        system.environment_changed();
    }
    Ok(())
}

pub(crate) fn remove(system: &dyn System, names: &Names, programs: &Path) -> Result<(), String> {
    system.unset(RUN_KEY, &names.product)?;
    let key = names.environment_key();
    let (path, kind) = path(system, &key)?;
    match path_without(&path, programs) {
        None => return Ok(()),
        Some(shorter) if shorter.is_empty() => system.unset(&key, "Path")?,
        Some(shorter) => system.set(&key, &Value::text("Path", kind, &shorter))?,
    }
    system.environment_changed();
    Ok(())
}

/// The person's PATH and its type, which stays as it is.
fn path(system: &dyn System, key: &str) -> Result<(String, u32), String> {
    let values = system.values(key)?.unwrap_or_default();
    let value = values
        .into_iter()
        .find(|value| value.name.eq_ignore_ascii_case("Path"));
    match value {
        None => Ok((String::new(), Value::EXPANDED)),
        Some(value) => match value.as_text() {
            Some(text) => Ok((text, value.kind)),
            None => Err("PATH in the registry is no text".to_owned()),
        },
    }
}

/// PATH with the folder at its end; `None` when it is in it already.
fn path_with(path: &str, folder: &Path) -> Option<String> {
    if path
        .split(';')
        .any(|part| same_path(Path::new(part.trim()), folder))
    {
        return None;
    }
    let path = path.trim_end_matches(';');
    let folder = folder.display();
    Some(if path.is_empty() {
        folder.to_string()
    } else {
        format!("{path};{folder}")
    })
}

/// PATH without the folder; `None` when it is not in it.
fn path_without(path: &str, folder: &Path) -> Option<String> {
    let kept: Vec<&str> = path
        .split(';')
        .filter(|part| !same_path(Path::new(part.trim()), folder))
        .collect();
    (kept.len() < path.split(';').count()).then(|| kept.join(";"))
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn path_holds_the_folder_once_and_keeps_the_rest_as_it_was() {
        let folder = Path::new(r"C:\Users\a\AppData\Local\Programs\durablebrowsers");
        let ours = folder.to_str().unwrap();
        let other = r"%USERPROFILE%\bin;;C:\Go\bin";
        let with = path_with(&format!("{other};"), folder).unwrap();
        assert_eq!(with, format!("{other};{ours}"));
        assert_eq!(path_with(&with, folder), None);
        assert_eq!(
            path_with(
                &with.to_uppercase().replace("BROWSERS", r"BROWSERS\"),
                folder
            ),
            None
        );
        assert_eq!(path_with("", folder).unwrap(), ours);
        assert_eq!(path_without(&with, folder).unwrap(), other);
        assert_eq!(path_without(other, folder), None);
        assert_eq!(path_without(ours, folder).unwrap(), "");
    }
}
