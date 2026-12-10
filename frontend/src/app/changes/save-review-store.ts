import { Injectable, computed, inject, signal } from '@angular/core';
import { DesktopGateway } from '../core/desktop-gateway';
import { AccountStore } from '../account/account-store';
import type { desktop, types } from '../../../wailsjs/go/models';

export type SaveReviewPhase = 'closed' | 'reviewing' | 'saving' | 'done' | 'error';

const CANCELLED_MARKER = 'file selection was cancelled';

/**
 * Drives the save-review screen (docs/desktop-v1-plan.md Phase 5): review
 * current checksum status and pending changes before committing, then
 * ChooseAndSaveAs does dialog + correct-a-clone + post-verify + write as one
 * backend call. Cancelling the native save dialog returns to review rather
 * than surfacing an error.
 */
@Injectable({ providedIn: 'root' })
export class SaveReviewStore {
  private readonly gateway = inject(DesktopGateway);
  private readonly account = inject(AccountStore);

  private readonly phaseState = signal<SaveReviewPhase>('closed');
  private readonly checksumState = signal<types.ChecksumSummary | null>(null);
  private readonly diffState = signal<types.DiffSummary | null>(null);
  private readonly outcomeState = signal<types.SaveOutcome | null>(null);
  private readonly errorMessageState = signal('');
  private readonly iterationState = signal<desktop.IterationSummary | null>(null);
  private readonly iterationErrorState = signal('');

  readonly phase = this.phaseState.asReadonly();
  readonly checksum = this.checksumState.asReadonly();
  readonly diff = this.diffState.asReadonly();
  readonly outcome = this.outcomeState.asReadonly();
  readonly errorMessage = this.errorMessageState.asReadonly();
  /** The map iteration stored from the last save, when a vehicle was selected. */
  readonly iteration = this.iterationState.asReadonly();
  readonly iterationError = this.iterationErrorState.asReadonly();
  /** Notes stored with the iteration. */
  readonly notes = signal('');
  /** The vehicle the save will also be stored to, if any. */
  readonly vehicle = computed(() => (this.account.signedIn() && this.account.canUpload() ? this.account.vehicle() : null));

  async open(): Promise<void> {
    this.phaseState.set('reviewing');
    this.outcomeState.set(null);
    this.errorMessageState.set('');
    this.iterationState.set(null);
    this.iterationErrorState.set('');
    try {
      const [checksum, diff] = await Promise.all([this.gateway.verifyChecksums(), this.gateway.getDiff()]);
      this.checksumState.set(checksum);
      this.diffState.set(diff);
    } catch (error) {
      this.errorMessageState.set(error instanceof Error ? error.message : String(error));
      this.phaseState.set('error');
    }
  }

  close(): void {
    this.phaseState.set('closed');
  }

  async confirmSave(): Promise<void> {
    this.phaseState.set('saving');
    this.errorMessageState.set('');
    try {
      if (this.vehicle()) {
        const result = await this.account.saveAsIteration(this.notes());
        this.outcomeState.set(result.save);
        this.iterationState.set(result.iteration ?? null);
        this.iterationErrorState.set(result.iterationError ?? '');
        if (result.iteration) this.notes.set('');
      } else {
        this.outcomeState.set(await this.gateway.chooseAndSaveAs());
      }
      this.phaseState.set('done');
    } catch (error) {
      const message = error instanceof Error ? error.message : String(error);
      if (message.includes(CANCELLED_MARKER)) {
        this.phaseState.set('reviewing');
        return;
      }
      this.errorMessageState.set(message);
      this.phaseState.set('error');
    }
  }
}
