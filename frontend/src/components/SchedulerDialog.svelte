<script lang="ts">
  import Icon from "./Icon.svelte";
  import { store } from "../lib/store.svelte";

  const saved = store.settings?.schedule ?? { enabled: false, start: "02:00", stop: "", days: [], whenDone: "" };
  let enabled = $state(saved.enabled);
  let start = $state(saved.start || "02:00");
  let stop = $state(saved.stop);
  let useStop = $state(!!saved.stop);
  let days = $state<number[]>(saved.days.length ? [...saved.days] : [0, 1, 2, 3, 4, 5, 6]);
  let whenDone = $state(saved.whenDone);
  let saving = $state(false);

  // Monday first, as calendars in Ghana and most of the world show it.
  const DAYS = [
    { d: 1, s: "M", name: "Monday" },
    { d: 2, s: "T", name: "Tuesday" },
    { d: 3, s: "W", name: "Wednesday" },
    { d: 4, s: "T", name: "Thursday" },
    { d: 5, s: "F", name: "Friday" },
    { d: 6, s: "S", name: "Saturday" },
    { d: 0, s: "S", name: "Sunday" },
  ];

  const waiting = $derived(store.laterCount);

  function toggleDay(d: number) {
    days = days.includes(d) ? days.filter((x) => x !== d) : [...days, d];
  }

  const summary = $derived.by(() => {
    if (!enabled) return "Off. Downloads added with Later wait until you start them.";
    if (!days.length) return "Choose at least one day.";
    const which = days.length === 7 ? "Every day" : DAYS.filter((x) => days.includes(x.d)).map((x) => x.name.slice(0, 3)).join(", ");
    const until = useStop && stop ? `, stops at ${stop}` : ", runs until everything is done";
    const after = whenDone === "shutdown" ? ", then shuts the computer down" : "";
    return `${which} at ${start}${until}${after}.`;
  });

  async function save() {
    saving = true;
    const ok = await store.saveSchedule({
      enabled,
      start,
      stop: useStop ? stop : "",
      days: days.length === 7 ? [] : [...days].sort(),
      whenDone,
    });
    saving = false;
    if (ok) {
      store.schedulerOpen = false;
      store.toast(enabled ? "Schedule saved" : "Scheduler turned off");
    }
  }
</script>

<div class="scrim" role="presentation" onmousedown={(e) => e.target === e.currentTarget && (store.schedulerOpen = false)}>
  <div class="dialog sched" role="dialog" aria-modal="true" aria-labelledby="sched-title">
    <div class="dialog-head">
      <div class="chip-icon"><Icon name="calendar" size={17} stroke={1.5} /></div>
      <h2 id="sched-title">Scheduler</h2>
    </div>

    <div class="queue">
      <div class="qtext">
        <strong>{waiting === 1 ? "1 download" : `${waiting} downloads`} waiting</strong>
        <span>{waiting ? "Added with Later in the download popup." : "Press Later in the download popup to add some."}</span>
      </div>
      <button class="hx-btn soft small" disabled={!waiting} onclick={() => store.startScheduledNow()}>
        <Icon name="circlePlay" size={14} /> Start now
      </button>
    </div>

    <label class="line">
      <span class="name">Start them automatically</span>
      <input type="checkbox" role="switch" class="switch" bind:checked={enabled} aria-label="Start them automatically" />
    </label>

    <fieldset class="opts" disabled={!enabled}>
      <div class="times">
        <label class="time">
          <span class="k">Start at</span>
          <input type="time" bind:value={start} required aria-label="Start at" />
        </label>
        <div class="time">
          <label class="k stopk"><input type="checkbox" bind:checked={useStop} aria-label="Stop at a set time" /> Stop at</label>
          <input type="time" bind:value={stop} disabled={!useStop} aria-label="Stop at" />
        </div>
      </div>

      <div class="days" role="group" aria-label="Days">
        {#each DAYS as x (x.d)}
          <button type="button" class:on={days.includes(x.d)} aria-pressed={days.includes(x.d)} title={x.name} onclick={() => toggleDay(x.d)}>{x.s}</button>
        {/each}
      </div>

      <label class="when">
        <span class="k">When they finish</span>
        <select class="select" bind:value={whenDone} aria-label="When they finish">
          <option value="">Do nothing</option>
          <option value="shutdown">Shut down the computer</option>
        </select>
      </label>
    </fieldset>

    <p class="summary">{summary}</p>

    <div class="foot">
      <button class="hx-btn quiet" onclick={() => (store.schedulerOpen = false)}>Cancel</button>
      <button class="hx-btn pill" disabled={saving || (enabled && (!days.length || !start || (useStop && (!stop || stop === start))))} onclick={save}>Save</button>
    </div>
  </div>
</div>

<style>
  .sched {
    width: min(400px, calc(100vw - 32px));
    gap: 12px;
  }
  .queue {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 11px 12px;
    border-radius: 14px;
    background: var(--card);
  }
  .qtext {
    display: flex;
    flex: 1;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .qtext strong {
    font-size: 12.5px;
    font-weight: 650;
  }
  .qtext span {
    color: var(--text-3);
    font-size: 11px;
  }
  .small {
    flex: none;
    height: 30px;
    padding: 0 11px;
    font-size: 12px;
    background: var(--tile);
  }
  .line {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0 2px;
    cursor: pointer;
  }
  .name {
    font-weight: 600;
  }
  .opts {
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin: 0;
    padding: 0;
    border: 0;
    min-width: 0;
    transition: opacity 0.15s;
  }
  .opts:disabled {
    opacity: 0.45;
  }
  .times {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px;
  }
  .time,
  .when {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }
  .k {
    color: var(--text-3);
    font-size: 11.5px;
    font-weight: 500;
  }
  .stopk {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    cursor: pointer;
  }
  .stopk input {
    margin: 0;
    accent-color: var(--pill);
  }
  input[type="time"] {
    height: 34px;
    padding: 0 10px;
    border: 0;
    border-radius: 10px;
    background: var(--card);
    color: var(--text);
    font: inherit;
    font-size: 13px;
    font-variant-numeric: tabular-nums;
    color-scheme: dark;
  }
  :global(.theme-light) input[type="time"] {
    color-scheme: light;
  }
  input[type="time"]:disabled {
    opacity: 0.45;
  }
  .days {
    display: grid;
    grid-template-columns: repeat(7, 1fr);
    gap: 5px;
  }
  .days button {
    height: 30px;
    border-radius: 9px;
    background: var(--card);
    color: var(--text-2);
    font-size: 12px;
    font-weight: 650;
  }
  .days button:hover {
    color: var(--text);
  }
  .days button.on {
    background: var(--pill);
    color: var(--pill-text);
  }
  .summary {
    min-height: 16px;
    color: var(--text-2);
    font-size: 11.5px;
    line-height: 1.45;
  }
  .foot {
    display: flex;
    justify-content: flex-end;
    gap: 6px;
  }
</style>
