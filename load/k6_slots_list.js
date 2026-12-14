import http from 'k6/http';
import { check } from 'k6';

const baseURL = (__ENV.URL || 'https://localhost:8080').replace(/\/$/, '');
const room = __ENV.ROOM || '00000000-0000-4000-8000-000000000101';
const day = __ENV.DAY;

export const options = {
  scenarios: {
    slots: {
      executor: 'constant-arrival-rate',
      rate: 100,
      timeUnit: '1s',
      duration: '15s',
      preAllocatedVUs: 20,
      maxVUs: 100,
    },
  },
  thresholds: {
    'http_req_failed{operation:slots}': ['rate<=0.001'],
    'http_req_duration{operation:slots}': ['p(99)<200'],
    'checks{operation:slots}': ['rate>=0.999'],
    dropped_iterations: ['count==0'],
  },
};

export function setup() {
  if (!day) throw new Error('Set DAY to a scheduled UTC date in YYYY-MM-DD format');
  const login = http.post(`${baseURL}/dummyLogin`, JSON.stringify({ role: 'user' }), {
    headers: { 'Content-Type': 'application/json' },
  });
  if (login.status !== 200 || !login.json('token')) throw new Error('Dummy login failed');
  const url = `${baseURL}/rooms/${encodeURIComponent(room)}/slots/list?date=${encodeURIComponent(day)}`;
  const headers = { Authorization: `Bearer ${login.json('token')}` };
  const warmup = http.get(url, { headers });
  if (warmup.status !== 200 || !(warmup.json('slots') || []).length) {
    throw new Error('Choose a room and date with available slots');
  }
  return { url, headers };
}

export default function ({ url, headers }) {
  const tags = { operation: 'slots', name: 'GET /rooms/{roomId}/slots/list' };
  const response = http.get(url, { headers, tags });
  check(response, {
    'received available slots': (r) => r.status === 200 && Array.isArray(r.json('slots')),
  }, tags);
}
