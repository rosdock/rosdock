import { describe, expect, it } from 'vitest'
import { dnsKey, kindOf, splitAnswers, toneOf, validDNSName, validServerAddress, validTarget, type DNSResult } from './dnscheck'

describe('validServerAddress', () => {
  it('takes system and IP addresses with an optional port', () => {
    for (const a of ['system', '192.168.1.1', '192.168.1.1:5353', 'fd00::1', '[fd00::1]:5353', ' 10.0.0.1 ', '127.0.0.11', '223.1.1.1', '240.0.0.1', 'ff::1', '::ffff:192.168.1.1', '::224.0.0.1', '64:ff9b::255.255.255.255', '1:2:3:4:5:6:7:8', '[::ffff:10.0.0.1]:53']) {
      expect(validServerAddress(a), a).toBe(true)
    }
  })
  it('refuses names, broken addresses and ports', () => {
    for (const a of ['', 'dns.example.org', '192.0.2', '256.1.1.1', '01.2.3.4', '192.168.1.1:0', '192.168.1.1:70000', '[fd00::1]:0', '0.0.0.0', '255.255.255.255', '224.0.0.251:5353', '::', '[::]:53', 'ff02::fb', '::ffff:224.0.0.1', '::ffff:0.0.0.0', '::ffff:255.255.255.255', 'a:b', '1.2.3.4:123456', '::0.0.0.0', '1.2.3.4::1', '1.2.3.4::', '1:2:3:4:5:1.2.3.4::', '[fd00::1]', '1::2::3', '1:2:3:4:5:6:7:8:9', '::ffff:1.2.3.4:53', '12345::1', '::1.2.3']) {
      expect(validServerAddress(a), a).toBe(false)
    }
  })
})

describe('validServerAddress over TLS and HTTPS', () => {
  it('takes what the server takes', () => {
    for (const a of ['tls://1.1.1.1', 'tls://dns.quad9.net', 'tls://dns.quad9.net:8853', 'tls://[fd00::1]:853', 'tls://fd00::1', 'tls://[fd00::1]',
      'https://dns.quad9.net/dns-query', 'https://cloudflare-dns.com', 'https://192.168.1.1:8443/dns-query', 'https://[fd00::1]/q']) {
      expect(validServerAddress(a), a).toBe(true)
    }
  })
  it('refuses the rest', () => {
    for (const a of ['tls://', 'tls://0.0.0.0', 'tls://dns.quad9.net:0', 'tls://-bad.example', 'tls://a b', 'tls://[1.1.1.1]', 'tls://dns.example.org:853/x',
      'tls://1.2.3', 'http://dns.quad9.net/dns-query', 'https://user:pw@dns.quad9.net/', 'https://dns.quad9.net/dns-query?dns=x', 'https://dns.quad9.net/q#x',
      'https://dns.quad9.net/{?dns}', 'https://0.0.0.0/', 'https://', 'https://dns.quad9.net/a/../b', 'https://dns.quad9.net/a%2fb']) {
      expect(validServerAddress(a), a).toBe(false)
    }
  })
  it('knows the kind', () => {
    expect([kindOf('system'), kindOf('1.1.1.1'), kindOf('tls://x.example'), kindOf('https://x.example/q')]).toEqual(['system', 'dns', 'tls', 'https'])
  })
})

describe('validTarget', () => {
  it('takes an address of one machine or a name, without a port', () => {
    for (const a of ['', '192.168.1.10', 'fd00::10', 'proxy.example.org', 'proxy.example.org.', '_dmarc.example.org']) {
      expect(validTarget(a), a).toBe(true)
    }
    for (const a of ['0.0.0.0', 'a b', '*.example.org', 'x..y', '192.168.1.10:80', '[fd00::1]:80']) {
      expect(validTarget(a), a).toBe(false)
    }
  })
})

describe('validDNSName', () => {
  it('takes what the server takes', () => {
    for (const n of ['nas.example.org', 'Fotos.Example.org.', '_dmarc.example.org', ' a.example ']) {
      expect(validDNSName(n), n).toBe(true)
    }
    for (const n of ['', 'nas', '*.example.org', 'a b.example', 'a..example', '-a.example', 'a.123', 'http://a.example']) {
      expect(validDNSName(n), n).toBe(false)
    }
  })
  it('compares names without case and final dot', () => {
    expect(dnsKey(' A.Example. ')).toBe(dnsKey('a.example'))
  })
})

describe('splitAnswers', () => {
  const r = (server: string, state: DNSResult['state'], answers: string[] = [], name = 'a.example.org'): DNSResult => ({ container: 'c', name, server, state, answers })
  it('names the records that DNS servers answer differently', () => {
    const got = splitAnswers([
      r('Heim', 'ok', ['192.168.1.10']), r('Öffentlich', 'other-target', ['203.0.113.9']),
      r('Heim', 'ok', ['192.168.1.11'], 'b.example.org'), r('Öffentlich', 'ok', ['192.168.1.11'], 'b.example.org'),
      r('Heim', 'missing', [], 'c.example.org'), r('Öffentlich', 'failed', [], 'c.example.org'),
    ])
    expect([...got]).toEqual(['a.example.org||'])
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
