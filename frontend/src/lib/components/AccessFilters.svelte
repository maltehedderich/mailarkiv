<script lang="ts">
  import {
    MESSAGE_PROBLEM,
    readMessageNumber,
    type AccessFilter,
  } from "#lib/access-log/filter.js";
  import { ACTION_GROUPS, actionLabel } from "#lib/access-log/words.js";
  import type { AccessAccount } from "#lib/api.js";

  import DateFilter from "./DateFilter.svelte";
  import FilterChip from "./FilterChip.svelte";
  import FormField from "./FormField.svelte";

  // The access log's filters, a chip for each. One applies as soon as it's
  // set or removed.

  let {
    filter,
    accounts,
    onapply,
  }: {
    filter: AccessFilter;
    accounts: AccessAccount[];
    onapply: (changes: Partial<AccessFilter>) => void;
  } = $props();

  const id = $props.id();
  let personChip = $state<FilterChip>();
  let messageChip = $state<FilterChip>();
  let actionChip = $state<FilterChip>();

  // What each editor holds until Apply.
  const drafts = $state({ accountId: "", messageId: "", action: "" });
  let messageProblem = $state<string | null>(null);

  const person = $derived.by(() => {
    const { accountId } = filter;
    if (accountId === "") return null;
    const account = accounts.find((one) => String(one.id) === accountId);
    return account?.email ?? `account ${accountId}`;
  });

  function applyPerson(event: SubmitEvent) {
    event.preventDefault();
    personChip?.hide();
    onapply({ accountId: drafts.accountId });
  }

  function applyMessage(event: SubmitEvent) {
    event.preventDefault();
    const messageId = readMessageNumber(drafts.messageId);
    if (messageId === null) {
      messageProblem = MESSAGE_PROBLEM;
      document.getElementById(`${id}-message`)?.focus();
      return;
    }
    messageChip?.hide();
    onapply({ messageId });
  }

  function applyAction(event: SubmitEvent) {
    event.preventDefault();
    actionChip?.hide();
    onapply({ action: drafts.action });
  }
</script>

<div class="filters" role="group" aria-label="Filters">
  <FilterChip
    bind:this={personChip}
    label="Person"
    value={person}
    onopen={() => (drafts.accountId = filter.accountId)}
    onremove={() => onapply({ accountId: "" })}
  >
    <form autocomplete="off" novalidate onsubmit={applyPerson}>
      <label class="field">
        <span>Person</span>
        <select bind:value={drafts.accountId}>
          <option value="">Anyone</option>
          {#each accounts as account (account.id)}
            <option value={String(account.id)}>{account.email}</option>
          {/each}
        </select>
      </label>
      <button class="button large" type="submit">Apply</button>
    </form>
  </FilterChip>

  <FilterChip
    bind:this={messageChip}
    label="Message"
    value={filter.messageId === "" ? null : filter.messageId}
    onopen={() => {
      drafts.messageId = filter.messageId;
      messageProblem = null;
    }}
    onremove={() => onapply({ messageId: "" })}
  >
    <form autocomplete="off" novalidate onsubmit={applyMessage}>
      <FormField
        label="Message number"
        id="{id}-message"
        inputmode="numeric"
        bind:value={drafts.messageId}
        hint="As this log shows it. A message's history links here with its number filled in."
        problem={messageProblem}
      />
      <button class="button large" type="submit">Apply</button>
    </form>
  </FilterChip>

  <FilterChip
    bind:this={actionChip}
    label="Action"
    value={filter.action === "" ? null : actionLabel(filter.action)}
    onopen={() => (drafts.action = filter.action)}
    onremove={() => onapply({ action: "" })}
  >
    <form autocomplete="off" novalidate onsubmit={applyAction}>
      <label class="field">
        <span>Action</span>
        <select bind:value={drafts.action}>
          <option value="">Any action</option>
          {#each ACTION_GROUPS as { label, actions } (label)}
            <optgroup {label}>
              {#each Object.keys(actions) as name (name)}
                <option value={name}>{actionLabel(name)}</option>
              {/each}
            </optgroup>
          {/each}
        </select>
      </label>
      <button class="button large" type="submit">Apply</button>
    </form>
  </FilterChip>

  <DateFilter firstDay={filter.firstDay} lastDay={filter.lastDay} {onapply} />
</div>

<style>
  .filters {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-8);
  }

  form {
    display: grid;
    gap: var(--space-16);
  }

  /* A select is as wide as its longest option unless told otherwise. */
  select {
    width: 100%;
    min-width: 0;
  }

  button {
    justify-self: end;
  }
</style>
