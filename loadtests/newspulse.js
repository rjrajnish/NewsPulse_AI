// k6 run -e PASSWORD=... loadtests/newspulse.js
// Raise RATE_LIMIT_PER_MINUTE and the test user's token budget first, and use the fake LLM provider.
import http from 'k6/http';
import { check } from 'k6';

const base = `${__ENV.BASE || 'http://127.0.0.1:8080'}/api/v1`;
const json = { 'Content-Type': 'application/json' };

export const options = {
  scenarios: {
    stories: { executor: 'constant-vus', vus: 20, duration: '45s', exec: 'stories' },
    ask: { executor: 'constant-vus', vus: 5, duration: '45s', exec: 'ask' },
  },
  thresholds: {
    'http_req_duration{scenario:stories}': ['p(95)<300'],
    'http_req_waiting{scenario:ask}': ['p(95)<2000'], // Time to the first token.
    checks: ['rate>0.99'],
  },
};

export function setup() {
  const res = http.post(`${base}/auth/login`, JSON.stringify({ email: __ENV.EMAIL || 'editor@example.com', password: __ENV.PASSWORD }), { headers: json });
  return { headers: { ...json, Authorization: `Bearer ${res.json('access_token')}` } };
}

export function stories({ headers }) {
  check(http.get(`${base}/stories?limit=20`, { headers }), { 'stories 200': (r) => r.status === 200 });
}

export function ask({ headers }) {
  const res = http.post(`${base}/ask`, JSON.stringify({ question: 'Why was the Harbour Bridge closed?' }), { headers });
  check(res, { 'answer finished': (r) => r.status === 200 && r.body.includes('event: done') });
}
