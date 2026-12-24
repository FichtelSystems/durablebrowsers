//! Which stored secrets were filled in a session, and whether a script ran in it: kept with the session, over
//! every browser that carries it. Another session on its profile starts without.

use page::{Marks, SecretKind, Tabs};
use secrets::ValueKind;

use crate::{Host, stored};

impl Host {
    /// Has a new browser of a session know what was filled in those before it, and writes down what is
    /// filled from now on.
    pub(crate) fn remember(&self, session: &str, tabs: &Tabs) {
        let marks = read(self.0.store.marks(session));
        let values = self.0.secrets.values(&marks.filled);
        let values = values.iter().map(|(text, kind)| {
            let kind = match kind {
                ValueKind::Password => SecretKind::Password,
                ValueKind::Text => SecretKind::Text,
            };
            (text.expose(), kind)
        });
        let (store, id) = (self.0.store.clone(), session.to_string());
        tabs.remember(marks, values, move |marks| {
            let text = serde_json::to_string(marks).unwrap_or_default();
            store.set_marks(&id, &text).map_err(stored)
        });
    }
}

fn read(kept: store::Result<String>) -> Marks {
    let marks = match kept {
        Ok(text) if text.is_empty() => Some(Marks::default()),
        Ok(text) => serde_json::from_str(&text).ok(),
        Err(_) => None,
    };
    // What cannot be read may have said anything.
    marks.unwrap_or_else(|| Marks {
        scripted: true,
        filled: vec![String::new()],
    })
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn marks_that_cannot_be_read_close_everything() {
        assert_eq!(read(Ok(String::new())), Marks::default());
        let marks = Marks {
            scripted: false,
            filled: vec!["shop".into()],
        };
        assert_eq!(read(Ok(serde_json::to_string(&marks).unwrap())), marks);
        for broken in [
            Ok("{\"scripted\": 5}".to_string()),
            Err(store::Error::Database("gone".into())),
        ] {
            let read = read(broken);
            assert!(read.scripted && !read.filled.is_empty());
        }
    }
}
