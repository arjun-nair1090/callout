import type { PhaseName } from './api'

export const PHASE_NAME: Record<PhaseName, string> = { idle: 'Idle', download: 'Download', upload: 'Upload' }

// One planned test phase and how many probes it sends.
export type PlanStep = { phase: PhaseName; probes: number }
