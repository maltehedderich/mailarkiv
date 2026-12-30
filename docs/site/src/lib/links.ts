const repository = "https://github.com/maltehedderich/mailarkiv";
const website = "https://mailarkiv.com";

/** Where the header and the footer lead outside this site. */
export const links = {
  repository,
  license: `${repository}/blob/main/LICENSE`,
  website,
  getStarted: `${website}/get-started`,
  scope: `${website}/scope`,
  impressum: `${website}/impressum`,
  privacy: `${website}/privacy`,
} as const;
