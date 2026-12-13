// Emergency stop (fork addition, api/estop.go): one switch that halts all target-facing work.

export interface EmergencyStop {
  active: boolean
  reason?: string
  by?: string
  since?: string
}

export const estopKey = ['emergency-stop'] as const

async function request(init?: RequestInit): Promise<EmergencyStop> {
  const res = await fetch('/api/emergency-stop', init)
  if (!res.ok) {
    const body = await res.json().catch(() => null)
    throw new Error(body?.error ?? `${res.status} ${res.statusText}`)
  }
  return (await res.json()) as EmergencyStop
}

export function getEmergencyStop() {
  return request()
}

export function setEmergencyStop(active: boolean, reason = '') {
  return request({
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ active, reason }),
  })
}
