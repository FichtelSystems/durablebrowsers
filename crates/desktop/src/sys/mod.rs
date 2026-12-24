//! What only the system itself can say or do.

#[cfg(windows)]
pub(crate) mod registry;
#[cfg(windows)]
mod windows;

#[cfg(windows)]
pub(crate) use windows::*;

#[cfg(not(windows))]
pub(crate) use nothing::*;

#[cfg(not(windows))]
mod nothing {
    use std::io;

    use crate::setup::Process;

    pub(crate) fn processes() -> Vec<Process> {
        Vec::new()
    }

    pub(crate) fn end(_process: &Process) -> io::Result<()> {
        Err(io::ErrorKind::Unsupported.into())
    }

    pub(crate) fn let_forward() {}

    pub(crate) fn keep_own_output() {}

    pub(crate) fn environment_changed() {}

    pub(crate) mod registry {
        use crate::setup::Value;

        const NONE: &str = "there is no registry here";

        pub(crate) fn values(_key: &str) -> Result<Option<Vec<Value>>, String> {
            Ok(None)
        }

        pub(crate) fn set(_key: &str, _value: &Value) -> Result<(), String> {
            Err(NONE.to_owned())
        }

        pub(crate) fn unset(_key: &str, _name: &str) -> Result<(), String> {
            Ok(())
        }

        pub(crate) fn remove_key(_key: &str) -> Result<(), String> {
            Ok(())
        }
    }
}
