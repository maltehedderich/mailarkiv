<!-- The host shows this page, with status 404, at any address it has no file
     for. -->
<svelte:head>
  <title>Page not found · MailArkiv</title>
  <meta name="robots" content="noindex" />
</svelte:head>

<div data-pagefind-ignore="all">
  <h1>Page not found</h1>
  <p>
    The documentation has no page at this address. The menu lists every page,
    and the <a href="/">overview</a> says what each one covers.
  </p>
</div>

<style>
  p {
    max-width: var(--measure);
    margin-top: var(--space-24);
  }
</style>
