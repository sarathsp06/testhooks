<script lang="ts">
	import { Lock, AlertCircle, LoaderCircle } from 'lucide-svelte';

	let { name, onUnlock }: {
		/** The endpoint's name, when it has one. */
		name?: string;
		/** Try the password; reject with an Error whose message is shown. */
		onUnlock: (password: string) => Promise<void>;
	} = $props();

	let password = $state('');
	let checking = $state(false);
	let error = $state('');
	let input: HTMLInputElement | undefined = $state();

	$effect(() => {
		input?.focus();
	});

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!password || checking) return;
		checking = true;
		error = '';
		try {
			await onUnlock(password);
		} catch (err) {
			error = err instanceof Error ? err.message : String(err);
			input?.select();
		} finally {
			checking = false;
		}
	}
</script>

<div class="flex justify-center px-4 py-16">
	<form onsubmit={submit} class="w-full max-w-sm flex flex-col gap-4 bg-surface border border-line rounded-[14px] p-6">
		<div class="flex items-center gap-2">
			<Lock class="w-4 h-4 text-accent" />
			<h1 class="m-0 text-base font-semibold text-ink">{name ? `${name} is password-protected` : 'This endpoint is password-protected'}</h1>
		</div>
		<p class="m-0 text-sm leading-normal text-body">
			Its requests are encrypted. Enter the password to read them in this tab. The password never leaves your browser.
		</p>
		<label class="flex flex-col gap-1.5">
			<span class="text-[13px] font-medium text-soft">Password</span>
			<input
				bind:this={input}
				bind:value={password}
				type="password"
				autocomplete="current-password"
				aria-invalid={!!error}
				class="text-sm text-ink px-3 py-2.5 border rounded-[10px] bg-page focus:outline-none focus:border-accent {error ? 'border-danger/60' : 'border-line-strong'}"
			/>
		</label>
		{#if error}
			<p class="m-0 text-sm text-danger flex items-start gap-1.5" role="alert">
				<AlertCircle class="w-4 h-4 flex-shrink-0 mt-px" />
				{error}
			</p>
		{/if}
		<button
			type="submit"
			disabled={!password || checking}
			class="flex items-center justify-center gap-2 rounded-[10px] bg-ink text-on-ink text-sm font-medium px-4 py-2.5 disabled:opacity-50 cursor-pointer disabled:cursor-default"
		>
			{#if checking}<LoaderCircle class="w-4 h-4 animate-spin" />Unlocking…{:else}Unlock{/if}
		</button>
	</form>
</div>
