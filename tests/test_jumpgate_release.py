"""Offline contract checks for the private multi-architecture image."""
from pathlib import Path
import re
import unittest

ROOT = Path(__file__).resolve().parents[1]
EE = (ROOT / 'Dockerfile-ee').read_text()


class JumpGateImageTest(unittest.TestCase):
    def test_pin_in_ee_dockerfile_only(self):
        pins = re.findall(r'^ARG JUMPGATE_RELEASE=(.*)$', EE, re.M)
        self.assertEqual(len(pins), 1)
        self.assertRegex(pins[0], r'^[\w][\w.-]{0,127}$')
        self.assertNotEqual(pins[0], 'latest')
        self.assertRegex(EE, r'(?m)^ARG JUMPGATE_REVISION=[0-9a-f]{40}$')
        self.assertRegex(EE, r'(?m)^ARG JUMPGATE_DIGEST=sha256:[0-9a-f]{64}$')
        self.assertIn('FROM registry.fit2cloud.com/jumpserver/jumpgate:'
                      '${JUMPGATE_RELEASE}@${JUMPGATE_DIGEST} AS gate', EE)
        self.assertIn('org.jumpserver.gateway.digest="${JUMPGATE_DIGEST}"', EE)
        self.assertNotIn('jumpgate', (ROOT / 'Dockerfile').read_text().lower())
        self.assertNotIn('jumpgate', (ROOT / 'docker-bake.hcl').read_text().lower())

    def test_copy_runtime_and_verify_identity(self):
        self.assertEqual(re.findall(r'^COPY --from=gate (\S+) \1$', EE, re.M), [
            '/usr/local/bin/jumpgate', '/usr/share/jumpgate', '/usr/share/doc/jumpgate'])
        self.assertIn('test "$(cat /usr/share/jumpgate/IMAGE_TAG)" = "$JUMPGATE_RELEASE"', EE)
        self.assertIn('test "$(cat /usr/share/jumpgate/REVISION)" = "$JUMPGATE_REVISION"', EE)
        self.assertIn('test -s /usr/share/doc/jumpgate/licenses/tongsuo', EE)
        for lib in ('ssl', 'crypto'):
            self.assertIn(f'lib{lib}.so.3 => /usr/share/jumpgate/tlcp/lib/', EE)

    def test_adapter_uses_one_binary_for_current_and_legacy_commands(self):
        binary = 'jms-gateway-adapter'
        self.assertIn('COPY gateway-adapter/*.go ./', EE)
        self.assertIn(f'COPY --from=adapter /{binary} /usr/local/bin/{binary}', EE)
        for alias in ('jumpgate-jms', 'jumpwaf-jms'):
            self.assertIn(f'ln -s {binary} /usr/local/bin/{alias}', EE)
        self.assertNotIn(binary, (ROOT / 'Dockerfile').read_text())

    def test_no_source_checkout_or_release_download(self):
        for legacy in ('jumpgate_token', 'api.github.com', 'extract-release', 'gate-download',
                       'gateway-tlcp', 'jumpgate:local', 'JUMPGATE_IMAGE'):
            self.assertNotIn(legacy, EE)
        self.assertIn('FROM jumpserver/web:${VERSION}-ce', EE)
        self.assertIn('org.jumpserver.web.engines="nginx,jumpgate"', EE)
