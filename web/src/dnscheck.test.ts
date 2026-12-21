import { describe, expect, it } from 'vitest'
import { toneOf, validServerAddress, type DNSResult } from './dnscheck'

describe('validServerAddress', () => {
  it('takes system and IP addresses with an optional port', () => {
    for (const a of ['system', '192.168.1.1', '192.168.1.1:5353', 'fd00::1', '[fd00::1]:5353', ' 10.0.0.1 ', '127.0.0.11', '223.1.1.1', '240.0.0.1', 'ff::1', '::ffff:192.168.1.1', '::224.0.0.1', '64:ff9b::255.255.255.255', '1:2:3:4:5:6:7:8', '[::ffff:10.0.0.1]:53']) {
      expect(validServerAddress(a), a).toBe(true)
    }
  })
  it('refuses names, broken addresses and ports', () => {
    for (const a of ['', 'dns.example.org', '192.0.2', '256.1.1.1', '01.2.3.4', '192.168.1.1:0', '192.168.1.1:70000', '[fd00::1]:0', 'tls://1.1.1.1', '0.0.0.0', '255.255.255.255', '224.0.0.251:5353', '::', '[::]:53', 'ff02::fb', '::ffff:224.0.0.1', '::ffff:0.0.0.0', '::ffff:255.255.255.255', 'a:b', '1.2.3.4:123456', '::0.0.0.0', '1.2.3.4::1', '1.2.3.4::', '1:2:3:4:5:1.2.3.4::', '[fd00::1]', '1::2::3', '1:2:3:4:5:6:7:8:9', '::ffff:1.2.3.4:53', '12345::1', '::1.2.3']) {
      expect(validServerAddress(a), a).toBe(false)
    }
  })
})

describe('toneOf', () => {
  const r = (state: DNSResult['state'], report = false): DNSResult => ({ container: 'c', name: 'a.example.org', server: 'System', state, report })
  it('is red only for a finding', () => {
    expect(toneOf(r('ok'))).toBe('ok')
    expect(toneOf(r('missing'))).toBe('warn')
    expect(toneOf(r('missing', true))).toBe('error')
    expect(toneOf(r('other-target', true))).toBe('error')
    expect(toneOf(r('failed'))).toBe('warn')
    expect(toneOf(r('skipped'))).toBe('quiet')
    expect(toneOf(r('pending'))).toBe('quiet')
  })
})
