import "unplugin-icons/types/svelte";

import type { OAuthMailbox } from "#lib/api.js";

declare global {
  namespace App {
    interface PageState {
      /** What a sign-in at Google just opened, for the drawer that saves it. */
      oauthMailbox?: OAuthMailbox;
      /** What a save just did, for the page that it opens to say. */
      news?: string;
    }
  }
}
