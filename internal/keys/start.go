package keys

import "github.com/FichtelSystems/durablebrowsers/internal/store"

// EndAtStart ends, at a start of the daemon, everything of an earlier start that a program on the daemon's port
// could have been handed while the daemon was away, and says what it ended:
//   - every login, the window's too (#108): a login is bound to the page's origin of the start it was made in,
//     which no later start serves, so none could sign in again;
//   - every view link (#141): its token is in the embed page's address, which a reload of the frame that embeds it
//     sends to whatever answers on the port, and the embed page sends it on every socket it tries there. What a
//     stranger heard then shows nothing at the start that comes back.
//
// The daemon serves nothing before it ran.
func EndAtStart(st *store.Store) (logins []string, views int64, err error) {
	if logins, err = st.RevokeAllLogins(); err != nil {
		return nil, 0, err
	}
	if views, err = st.RevokeAllViewTokens(store.Now()); err != nil {
		return nil, 0, err
	}
	return logins, views, nil
}
