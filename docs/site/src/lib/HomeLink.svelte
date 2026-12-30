<script lang="ts">
  import logo from "../../../brand/logo/lockup-horizontal-on-dark.svg";
</script>

<!-- The logo with this site's name, for the header and the footer. -->
<a class="home" href="/">
  <img src={logo} alt="MailArkiv" width="114" height="24" />
  <span>Docs</span>
</a>

<style>
  /* The logo's clear space is a quarter of its 24 px tile: 6 px. */
  .home {
    display: flex;
    align-items: center;
    gap: var(--space-16);
    width: max-content;
    padding: var(--space-6);
    margin: calc(-1 * var(--space-6));
    border-radius: var(--radius-small);
    color: var(--text-1);
    font-size: var(--size-small);
    font-weight: var(--weight-medium);
    text-decoration: none;
  }

  img {
    display: block;
    width: auto;
    height: 24px;
  }

  span {
    padding-left: var(--space-16);
    border-left: 1px solid var(--line-strong);
  }

  .home:hover span {
    text-decoration: underline;
    text-decoration-thickness: 1px;
  }

  /* 44 px tall for fingers. The margin takes the padding back, so nothing
     moves. */
  @media (width < 600px), (pointer: coarse) {
    .home {
      padding-block: var(--space-10);
      margin-block: calc(-1 * var(--space-10));
    }
  }
</style>
