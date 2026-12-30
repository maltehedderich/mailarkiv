# Contributing to MailArkiv

Bug reports, fixes, and corrections to the documentation are welcome. Before you write a feature, ask in an issue and wait for a yes.

MailArkiv has one maintainer, Malte Hedderich. A review can take a while, and a good change may still be declined because someone has to maintain it afterwards.

## Report a bug or ask a question

Ask a question in [Q&A](https://github.com/maltehedderich/mailarkiv/discussions/categories/q-a).

Report a bug in an [issue](https://github.com/maltehedderich/mailarkiv/issues). Include the MailArkiv version, how you installed it, what you did, what you expected, and what happened instead.

Reports from mail servers other than Dovecot and Postfix, which we [test with](README.md), help most.

Never attach real mail, passwords, or logs that contain personal data. Rebuild the problem with a made-up message, or describe it.

**Report a security problem [privately](https://github.com/maltehedderich/mailarkiv/security/advisories/new)**, not in an issue or a discussion.

## Before you write code

- **Small fixes:** open a pull request directly.
- **Features, new dependencies, and changes to the archive format or the API:** ask in an issue first. An open issue isn't a go-ahead, because some are only notes for later. If one interests you, comment on it and wait for an answer.

The [product scope](docs/PRODUCT.md) says what belongs in MailArkiv and what doesn't.

## Make the change

1. Set up your machine with the [development guide](docs/DEVELOPMENT.md).
2. Read the [engineering constitution](.specify/memory/constitution.md) and the [repository guidelines](AGENTS.md). They cover tests, code comments, writing style, and commit messages.
3. Keep the pull request to one change. Update the documentation it affects, and use only made-up mail in tests and examples.
4. Run the [checks your change needs](AGENTS.md#checks), and say in the pull request which ones you couldn't run.

You can use AI tools. Read and test what they produce before you submit it, and be ready to explain it in review. A pull request its author can't explain will be closed.

Your name and email address in a commit are public and stay in the history. GitHub can give you [a private address for commits](https://docs.github.com/en/account-and-profile/how-tos/email-preferences/setting-your-commit-email-address).

## Terms for contributions

In short: you keep your copyright, and Malte Hedderich may use your contribution under any license, including commercial ones.

These terms cover everything you submit for inclusion in MailArkiv, such as code, tests, documentation, and designs, whether in a pull request or as a patch in an issue. You accept them by ticking the box in the pull request, or by submitting the contribution with a link to them. The version on `main` at that time applies.

1. **You keep your copyright.** You can use your contribution anywhere else, under any terms you like.
2. **You grant a license.** You give Malte Hedderich a non-exclusive, worldwide, perpetual, irrevocable, and royalty-free license to use, copy, change, publish, distribute, and sell your contribution, in any form, alone or as part of MailArkiv or another product. The license can be transferred and sublicensed, and Malte Hedderich may license your contribution to others under any terms, including commercial and proprietary ones.
3. **The license includes patents.** It covers every patent claim you can license that your contribution infringes, either alone or combined with the version of MailArkiv you submitted it for.
4. **The public gets it too.** Every version of MailArkiv published in this repository with your contribution in it is available under the [license](LICENSE) that version carries. For a version under the Functional Source License, that includes the Apache License 2.0 two years after it's published, and that grant can't be taken back.
5. **You have the right to submit it.** You wrote the contribution yourself, or you're allowed to submit it under these terms. If your employer or a client has rights in your work, they have agreed. If part of it comes from someone else, the pull request says which part, where it's from, and its license.
6. **Nobody owes anything further.** You aren't paid for the contribution, and it may be declined, changed, or removed later. You don't have to support it, and you provide it as is, without warranties, as far as the law allows. The Git history credits you as the author, and MailArkiv doesn't have to name you anywhere else.
