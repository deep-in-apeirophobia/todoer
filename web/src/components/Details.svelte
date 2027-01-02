<script lang="ts">
	// What is inside a todo: steps, notes, and the optional things.
	import type { Project, Todo } from "../lib/api";
	import { addStep, app, colorOf, edit, editStep, keyOf, remove, removeStep, stepKeyOf } from "../lib/store.svelte";
	import Check from "./Check.svelte";
	import CopyMenu from "./CopyMenu.svelte";
	import Highlight from "./Highlight.svelte";
	import Mark from "./Mark.svelte";
	import Writing from "./Writing.svelte";

	interface Props {
		todo: Todo;
		mode: "today" | "inbox" | "past";
		projects: Project[];
		onclose: () => void;
	}
	let { todo, mode, projects, onclose }: Props = $props();

	const fixed = $derived(mode === "past");
	const from = $derived(
		[todo.source && `From ${todo.source}`, todo.added_by && `${todo.source ? "added" : "Added"} by ${todo.added_by}`]
			.filter(Boolean)
			.join(", "),
	);
	const uid = $props.id();

	/** From one step to the next or the one before. Past either end is the line
	 *  for a new step: writing steps never leaves the steps. */
	function goOn(field: HTMLElement, by: 1 | -1) {
		const fields = [...(field.closest("ul")?.querySelectorAll("textarea") ?? [])];
		fields.at((fields.indexOf(field as HTMLTextAreaElement) + by) % fields.length)?.focus();
	}

	// What is in the project field, while it is being typed too: a name the
	// server knows is highlighted as soon as it is whole, and a new one once
	// the server has answered with its color.
	let named = $derived(todo.project);
	const color = $derived(colorOf(named.trim()));
</script>

<div class="details">
	{#if todo.subitems.length || !fixed}
		<ul class="steps">
			{#each todo.subitems as sub (stepKeyOf(sub.id))}
				<li class={{ done: sub.done }}>
					<Check
						small
						checked={sub.done}
						seed={stepKeyOf(sub.id)}
						label={sub.title}
						onchange={(done) => editStep(todo.id, sub.id, { done })}
					/>
					<div class="step">
						<Writing
							text={sub.title}
							struck={sub.done}
							seed={stepKeyOf(sub.id)}
							editable={!fixed}
							label="Step"
							onsave={(title) => editStep(todo.id, sub.id, { title })}
							onenter={(field) => goOn(field, 1)}
							onempty={(field) => {
								goOn(field, -1);
								removeStep(todo.id, sub.id);
							}}
						/>
					</div>
					{#if !sub.done && !todo.done}
						<CopyMenu {todo} step={sub} size={16} />
					{/if}
					{#if !fixed}
						<button
							type="button"
							class="icon remove"
							aria-label="Remove the step {sub.title}"
							onclick={() => removeStep(todo.id, sub.id)}
						>
							<Mark name="cross" size={16} />
						</button>
					{/if}
				</li>
			{/each}
			{#if !fixed}
				<li class="new">
					<span class="plus"><Mark name="plus" size={16} /></span>
					<div class="step">
						<Writing
							text=""
							fresh
							editable
							placeholder="Add a step"
							label="Add a step"
							onsave={(title) => addStep(todo.id, title)}
						/>
					</div>
				</li>
			{/if}
		</ul>
	{/if}

	{#if !fixed}
		<div class="notes">
			<Writing
				text={todo.notes}
				multiline
				editable
				placeholder="Notes"
				label="Notes"
				onsave={(notes) => edit(todo.id, { notes })}
			/>
		</div>
		<div class="fields">
			<span class={["urgent", { on: todo.urgent }]}>
				<Check
					small
					checked={todo.urgent}
					seed={keyOf(todo.id) + 5}
					label="Urgent"
					onchange={(urgent) => edit(todo.id, { urgent })}
				>
					<span aria-hidden="true">Urgent</span>
				</Check>
			</span>
			<span class={["keep", { on: todo.keep }]}>
				<Check
					small
					checked={todo.keep}
					seed={keyOf(todo.id) + 6}
					label="Keep on today until done"
					onchange={(keep) => edit(todo.id, { keep })}
				>
					<span aria-hidden="true">Keep until done</span>
				</Check>
			</span>
			<span class="field">
				<label for="{uid}-due">Due</label>
				<input
					id="{uid}-due"
					type="date"
					class={{ unset: !todo.deadline }}
					value={todo.deadline}
					onchange={(e) => edit(todo.id, { deadline: e.currentTarget.value })}
				/>
				{#if todo.deadline}
					<button type="button" class="icon" aria-label="Remove the deadline" onclick={() => edit(todo.id, { deadline: "" })}>
						<Mark name="cross" size={16} />
					</button>
				{/if}
			</span>
			<span class="field">
				<label for="{uid}-project">Project</label>
				<span class="named" data-hl={color}>
					<!-- The same words under the field, as wide as they are written,
					     for the highlighter to cover. -->
					<span class="under" dir="auto" aria-hidden="true">
						<span class="word"><span>{named}</span><Highlight {color} seed={keyOf(todo.id)} /></span>
					</span>
					<input
						id="{uid}-project"
						type="text"
						dir="auto"
						list="{uid}-projects"
						maxlength="80"
						placeholder="none"
						autocomplete="off"
						autocapitalize="off"
						value={todo.project}
						oninput={(e) => (named = e.currentTarget.value)}
						onchange={(e) => edit(todo.id, { project: e.currentTarget.value.trim() })}
						onkeydown={(e) => e.key === "Enter" && e.currentTarget.blur()}
					/>
				</span>
				<datalist id="{uid}-projects">
					{#each projects as p (p.name)}
						<option value={p.name}></option>
					{/each}
				</datalist>
			</span>
		</div>
	{:else if todo.notes}
		<p class="notes" dir="auto">{todo.notes}</p>
	{/if}

	{#if app.guest}
		<p class="from"><a href="/login">Sign in to let agents work on your todos</a></p>
	{:else if !todo.done}
		<div class="fields">
			<span class={["goahead", { on: todo.agent_goahead }]}>
				<Check
					small
					checked={todo.agent_goahead ?? false}
					seed={keyOf(todo.id) + 7}
					label="Agent go-ahead. Let agents work on this task"
					onchange={(agent_goahead) => edit(todo.id, { agent_goahead })}
				>
					<span aria-hidden="true">Agent go-ahead</span>
				</Check>
			</span>
		</div>
	{/if}

	{#if from || todo.source_url}
		<p class="from">
			{#if from}{from}.{/if}
			{#if todo.source_url}
				<a href={todo.source_url} target="_blank" rel="noreferrer noopener">
					Open the original<Mark name="out" size={15} />
				</a>
			{/if}
		</p>
	{/if}

	<div class="foot">
		<!-- In the inbox, Dismiss is already on the row. -->
		{#if mode === "today"}
			<button type="button" class="quiet" onclick={() => remove(todo.id)}>Delete</button>
		{/if}
		<button type="button" class="quiet close" onclick={onclose}>Close</button>
	</div>
</div>

<style>
	.details {
		padding-bottom: 6px;
		font-size: var(--small);
	}
	.steps {
		margin: 0 0 0 -12px;
		padding: 0;
		list-style: none;
	}
	.steps li {
		display: grid;
		grid-template-columns: 40px minmax(0, 1fr) auto auto;
		align-items: start;
		--copy-width: 36px;
	}
	.step {
		padding-block: 10px;
		line-height: 24px;
	}
	.steps .done .step {
		color: var(--pencil);
	}
	.plus {
		display: grid;
		place-items: center;
		width: 40px;
		height: 44px;
		color: var(--pencil);
	}
	.icon {
		display: grid;
		place-items: center;
		width: 44px;
		height: 44px;
		color: var(--pencil);
	}
	.remove {
		grid-column: 4;
	}
	.notes {
		margin: 4px 0 6px;
		padding-block: 8px;
		line-height: 24px;
		color: var(--pencil);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}
	div.notes:focus-within {
		color: var(--ink);
	}
	/* With a mouse the steps can sit closer together. */
	@media (hover: hover) and (pointer: fine) {
		.steps li {
			--copy-height: 36px;
		}
		.step {
			padding-block: 6px;
		}
		.steps :global(.check),
		.plus,
		.steps .icon {
			height: 36px;
		}
	}
	.fields {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0 20px;
		margin-left: -12px;
		color: var(--pencil);
	}
	.urgent.on {
		color: var(--red);
		font-weight: 600;
	}
	.keep.on,
	.goahead.on {
		color: var(--ink);
	}
	.field {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		min-height: 44px;
		padding-left: 12px;
	}
	.field input {
		min-height: 32px;
		padding: 0 2px;
		border: 0;
		border-bottom: 1.5px solid var(--rule);
		border-radius: 0;
		background: none;
		color: var(--ink);
		font: inherit;
	}
	.field input[type="text"] {
		position: relative;
		width: 9em;
	}
	.named {
		position: relative;
		display: inline-flex;
	}
	.named[data-hl] input {
		color: var(--hl-ink);
	}
	.under {
		pointer-events: none;
		position: absolute;
		inset: 0;
		display: block;
		padding: 0 2px;
		line-height: 32px;
		white-space: pre;
	}
	.word {
		position: relative;
		display: inline-block;
		max-width: calc(100% + 10px);
		margin: 0 -5px;
		padding: 0 5px;
		line-height: 24px;
		vertical-align: middle;
	}
	.word > span {
		display: block;
		overflow: hidden;
		visibility: hidden;
	}
	.field input.unset {
		color: var(--pencil);
	}
	.field input::placeholder {
		color: var(--pencil);
		opacity: 1;
	}
	.field input:focus-visible {
		outline: 0;
		border-bottom-color: var(--ink);
	}
	.field .icon {
		margin-left: -10px;
		width: 36px;
	}
	.from {
		margin: 6px 0 0;
		overflow-wrap: anywhere;
		color: var(--pencil);
	}
	.from a {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		min-height: 32px;
		white-space: nowrap;
	}
	.foot {
		display: flex;
		margin: 2px -10px 0;
	}
	.close {
		margin-left: auto;
	}
</style>
