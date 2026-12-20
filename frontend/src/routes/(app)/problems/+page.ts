import { listProcessingProblems } from "#lib/api.js";
import { loadMessageList } from "#lib/list/load.js";

import type { PageLoad } from "./$types";

// As the message list: ?page=N goes to the server as typed, the list streams,
// and ?message=N opens that message's history over it.
export const load: PageLoad = (event) =>
  loadMessageList(listProcessingProblems, event);
