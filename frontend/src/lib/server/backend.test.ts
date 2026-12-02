import { describe, expect, it } from 'vitest';
import { forwardedHeaders } from './backend';

describe('forwardedHeaders', () => {
	it('keeps what the API reads and drops hop-by-hop headers', () => {
		const out = forwardedHeaders(
			new Headers({
				cookie: 'dys_session=abc',
				'content-type': 'multipart/form-data; boundary=x',
				'idempotency-key': '00000000-0000-4000-8000-000000000001',
				host: 'localhost:3000',
				connection: 'keep-alive',
				expect: '100-continue'
			})
		);
		expect(out.get('cookie')).toBe('dys_session=abc');
		expect(out.get('content-type')).toBe('multipart/form-data; boundary=x');
		expect(out.get('idempotency-key')).toBe('00000000-0000-4000-8000-000000000001');
		expect(out.has('host')).toBe(false);
		expect(out.has('connection')).toBe(false);
		expect(out.has('expect')).toBe(false);
	});
});
