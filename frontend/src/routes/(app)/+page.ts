import { listMessages } from "#lib/api.js";
import { loadMessageList } from "#lib/list/load.js";

import type { PageLoad } from "./$types";

// ?page=N goes to the server as typed. A bad value comes back as a 400 and
// shows the failed-load state. ?message=N opens that message's history, so Back
// and the return after sign-in reach it.
export const load: PageLoad = (event) => loadMessageList(listMessages, event);
