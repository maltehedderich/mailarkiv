<script lang="ts">
  import { untrack } from "svelte";

  import {
    INTAKE_GUIDE_URL,
    MICROSOFT_365_GUIDE_URL,
  } from "#lib/sources/describe.js";
  import {
    DOMAIN_PLACEHOLDER,
    domainOrPlaceholder,
    MICROSOFT_365_LISTED_ON,
    MICROSOFT_365_NETWORKS,
    missingMicrosoft365Networks,
  } from "#lib/sources/microsoft-365.js";

  import CopyValue from "./CopyValue.svelte";
  import DocsLink from "./DocsLink.svelte";
  import FormField from "./FormField.svelte";

  // The steps that connect Microsoft 365 to a source, with the source's
  // address and the administrator's domain filled in. The operator page
  // docs/operator/smtp-microsoft-365.md has the same steps, so change both.

  let {
    address,
    networks,
    waiting,
    domain = $bindable(),
  }: {
    /** The part of the source's address before the @. */
    address: string;
    networks: string[];
    /** Whether the source has no delivery yet. */
    waiting: boolean;
    /** As typed. The page keeps it, so a failed reload doesn't lose it. */
    domain: string;
  } = $props();

  const id = $props.id();

  const missing = $derived(missingMicrosoft365Networks(networks));
  // The steps start open while they're what comes next. Only a click changes
  // that, so the first delivery doesn't close them under the reader.
  let open = $state(
    untrack(() => waiting && missing.length < MICROSOFT_365_NETWORKS.length),
  );

  const filled = $derived(domainOrPlaceholder(domain));
  const journalAddress = $derived(`${address}@${filled}`);
</script>

<button
  class="button ghost ask"
  type="button"
  aria-expanded={open}
  aria-controls={id}
  onclick={() => (open = !open)}
>
  How do I connect Microsoft 365?
</button>

<div class="steps" {id} hidden={!open}>
  <p>
    Exchange Online can send a journal report about every message to this
    source. For that, you need:
  </p>
  <ul>
    <li>
      This server, reachable from the internet on port 25. Exchange Online can't
      use another port.
    </li>
    <li>A domain that you use for nothing else, and access to its DNS.</li>
    <li>
      A mailbox outside Microsoft 365 for reports that can't be delivered, on a
      server that doesn't depend on MailArkiv.
    </li>
    <li>
      An account with compliance admin permissions, to sign in to
      <DocsLink
        href="https://learn.microsoft.com/en-us/powershell/exchange/connect-to-exchange-online-powershell"
      >
        Exchange Online PowerShell
      </DocsLink>.
    </li>
  </ul>

  <ol>
    <li>
      <h3>1. Point the domain to MailArkiv</h3>
      <p>
        Don't add the domain to Microsoft 365. Exchange Online keeps mail for
        its own domains instead of sending it out.
      </p>
      <div class="domain">
        <FormField
          label="Domain"
          bind:value={domain}
          hint="Filled into the values below, and not saved. They say {DOMAIN_PLACEHOLDER} until you enter one."
          autocomplete="off"
          autocapitalize="none"
          spellcheck="false"
        />
      </div>
      <p>
        Create these DNS records. Replace SERVER-IP with this server's public
        address:
      </p>
      <CopyValue
        block
        name="list of DNS records"
        value={`smtp.${filled}. A SERVER-IP\n${filled}. MX 10 smtp.${filled}.`}
      />
      <p>
        Open port 25 in your firewall. Then connect from a machine outside your
        network:
      </p>
      <CopyValue
        block
        name="command that tests port 25"
        value={`nc smtp.${filled} 25`}
      />
      <p>
        The answer is <code>421 4.7.1 Not accepted from this network.</code>
        If there's none, a firewall or your hosting provider blocks port 25, or the
        name doesn't lead here yet. If MailArkiv runs in a container, look at
        <a href="/status">Status</a> too: under SMTP intake, Latest from must be
        the address you connected from. If it isn't,
        <DocsLink href="{INTAKE_GUIDE_URL}#real-addresses-in-a-container">
          fix the container's network
        </DocsLink>
        first.
      </p>
      <p>
        Now limit port 25 in your firewall to this source's networks, which are
        listed under Mail server below.
        {#if missing.length > 0}
          Microsoft also listed these on {MICROSOFT_365_LISTED_ON}, so add them
          to the source:
        {:else}
          They hold every network that Microsoft listed on
          {MICROSOFT_365_LISTED_ON}. MailArkiv doesn't follow changes to
          <DocsLink
            href="https://learn.microsoft.com/en-us/microsoft-365/enterprise/urls-and-ip-address-ranges"
          >
            Microsoft's list
          </DocsLink>.
        {/if}
      </p>
      {#if missing.length > 0}
        <CopyValue
          block
          name="list of missing networks"
          value={missing.join("\n")}
        />
      {/if}
    </li>

    <li>
      <h3>2. Set the mailbox for undeliverable reports</h3>
      <p>
        Exchange Online tries to deliver a report for up to 24 hours, then sends
        it to this mailbox. Without the mailbox, that report is lost, and
        Exchange Online refuses to create a journal rule. Neither this mailbox
        nor the address in the rule can be in Exchange Online. Use the mailbox
        for nothing else, because Microsoft doesn't journal messages that people
        send to it.
      </p>
      <p>
        The setting applies to the whole tenant, so look at what is there first:
      </p>
      <CopyValue
        block
        name="command that shows the mailbox"
        value="Get-TransportConfig | Format-List JournalingReportNdrTo"
      />
      <p>
        If the value is empty or <code>&lt;&gt;</code>, set your mailbox. If
        it's an address, the tenant's other journal rules use it. Keep it if
        that mailbox is outside Microsoft 365 and you can open it. Otherwise,
        ask whoever set it up before you replace it.
      </p>
      <p>Replace UNDELIVERED-MAILBOX with your mailbox's address:</p>
      <CopyValue
        block
        name="command that sets the mailbox"
        value={'Set-TransportConfig -JournalingReportNdrTo "UNDELIVERED-MAILBOX"'}
      />
      <p>
        If Exchange Online asks for
        <code>Enable-OrganizationCustomization</code>, run that once and try
        again. Then run the first command again, which must now show your
        address.
      </p>
    </li>

    <li>
      <h3>3. Create the journal rule</h3>
      <p>
        The reports go to this address. Keep it secret: every Microsoft 365
        customer sends from the same networks, so anyone among them who learns
        it could put a made-up report in your archive.
      </p>
      <CopyValue block name="journal address" value={journalAddress} />
      <p>
        This rule covers everyone in the tenant. To journal only some people,
        add <code>-Recipient</code> with the address of one mailbox or distribution
        group. You need no connector.
      </p>
      <CopyValue
        block
        name="command that creates the rule"
        value={`New-JournalRule -Name "MailArkiv" -JournalEmailAddress "${journalAddress}" -Scope Global -Enabled $true`}
      />
    </li>

    <li>
      <h3>4. Send a message, and wait for its report</h3>
      <p>
        Write from one mailbox in the tenant to another, with a third one in
        Bcc. Its report usually arrives within a minute. Last delivery, under
        Deliveries below, then shows the time by itself, and
        <a href="/">Messages</a> has the message.
      </p>
      <p>If nothing arrives:</p>
      <ul>
        <li>If MailArkiv refused the report, Deliveries usually says why.</li>
        <li>
          On <a href="/status">Status</a>, look at Latest from under SMTP
          intake. If it's one of Microsoft's addresses, this source doesn't
          allow its network.
        </li>
        <li>
          If Status shows no connection from Microsoft, check the DNS records.
          Then open port 25 to everyone again while you repeat the test from
          step 1, because the limit in your firewall blocks it.
        </li>
        <li>
          Otherwise, see what Exchange Online says about the report. The
          documentation explains
          <DocsLink href="{MICROSOFT_365_GUIDE_URL}#check-that-reports-arrive">
            what the answers mean
          </DocsLink>.
        </li>
      </ul>
      <CopyValue
        block
        name="command that traces the report"
        value={`Get-MessageTraceV2 -RecipientAddress "${journalAddress}" | Get-MessageTraceDetailV2 | Format-List Date, Event, Detail`}
      />
      <p>
        You don't have to send the message again after you fix the cause.
        Exchange Online tries again after about 15 minutes, and later about
        every hour.
      </p>
    </li>
  </ol>
</div>

<style>
  /* Its text starts on the content's edge. */
  .ask {
    justify-self: start;
    margin-inline-start: calc(-1 * var(--space-10));
  }

  .steps:not([hidden]) {
    display: grid;
    gap: var(--space-8);
  }

  p,
  .steps > ul,
  li > ul {
    max-width: 68ch;
    color: var(--text-2);
    text-wrap: pretty;
  }

  ul {
    margin: 0;
    padding-inline-start: var(--space-16);
  }

  ol {
    display: grid;
    gap: var(--space-24);
    margin: var(--space-12) 0 0;
    padding: 0;
    list-style: none;
  }

  ol > li {
    display: grid;
    gap: var(--space-8);
    min-width: 0;
  }

  h3 {
    color: var(--text-1);
    font-weight: var(--weight-medium);
  }

  p code {
    font-family: var(--font-mono);
    font-size: var(--size-evidence);
    font-variant-ligatures: none;
    overflow-wrap: anywhere;
  }

  .domain {
    max-width: var(--form-width-wide);
  }
</style>
