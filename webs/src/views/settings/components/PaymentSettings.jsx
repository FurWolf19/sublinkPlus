import { useCallback, useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';

import Alert from '@mui/material/Alert';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import CardHeader from '@mui/material/CardHeader';
import Chip from '@mui/material/Chip';
import CircularProgress from '@mui/material/CircularProgress';
import IconButton from '@mui/material/IconButton';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';

import CreditCardIcon from '@mui/icons-material/CreditCard';
import RefreshIcon from '@mui/icons-material/Refresh';
import SaveIcon from '@mui/icons-material/Save';

import { getPaymentSettings, updatePaymentSettings } from 'api/settings';

const EMPTY_FORM = {
  apiUrl: '',
  pid: '',
  merchantPrivateKey: '',
  platformPublicKey: '',
  publicBaseUrl: '',
  paymentType: ''
};

export default function PaymentSettings({ showMessage }) {
  const { t } = useTranslation();
  const [form, setForm] = useState(EMPTY_FORM);
  const [secret, setSecret] = useState({ hasPrivateKey: false, maskedPrivateKey: '' });
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);

  const applySettings = (data = {}) => {
    setForm({
      apiUrl: data.api_url || '',
      pid: data.pid || '',
      merchantPrivateKey: '',
      platformPublicKey: data.platform_public_key || '',
      publicBaseUrl: data.public_base_url || '',
      paymentType: data.payment_type || ''
    });
    setSecret({
      hasPrivateKey: Boolean(data.has_private_key),
      maskedPrivateKey: data.masked_private_key || ''
    });
  };

  const fetchSettings = useCallback(
    async (silent = false) => {
      if (!silent) setLoading(true);
      try {
        const response = await getPaymentSettings();
        applySettings(response.data || {});
      } catch (error) {
        showMessage(t('settings.paymentPanel.messages.loadFailed', { message: error.response?.data?.msg || error.message }), 'error');
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [showMessage, t]
  );

  useEffect(() => {
    fetchSettings();
  }, [fetchSettings]);

  const setField = (field, value) => {
    setForm((prev) => ({ ...prev, [field]: value }));
  };

  const handleSave = async () => {
    setSaving(true);
    try {
      await updatePaymentSettings({
        api_url: form.apiUrl.trim(),
        pid: form.pid.trim(),
        merchant_private_key: form.merchantPrivateKey.trim(),
        platform_public_key: form.platformPublicKey.trim(),
        public_base_url: form.publicBaseUrl.trim(),
        payment_type: form.paymentType.trim()
      });
      showMessage(t('settings.paymentPanel.messages.saveSuccess'));
      await fetchSettings(true);
    } catch (error) {
      showMessage(t('settings.paymentPanel.messages.saveFailed', { message: error.response?.data?.msg || error.message }), 'error');
    } finally {
      setSaving(false);
    }
  };

  return (
    <Card variant="outlined">
      <CardHeader
        title={t('settings.paymentPanel.title')}
        subheader={t('settings.paymentPanel.subheader')}
        avatar={<CreditCardIcon color="primary" />}
        action={
          <Tooltip title={t('common.refresh')}>
            <IconButton type="button" onClick={() => fetchSettings()} disabled={loading || saving}>
              <RefreshIcon />
            </IconButton>
          </Tooltip>
        }
      />
      <CardContent>
        {loading ? (
          <Box sx={{ display: 'flex', justifyContent: 'center', py: 4 }}>
            <CircularProgress size={28} />
          </Box>
        ) : (
          <Stack spacing={2.5} sx={{ maxWidth: 820 }}>
            <Alert severity="info">{t('settings.paymentPanel.privateKeyHint')}</Alert>

            <Stack direction="row" spacing={1} alignItems="center" useFlexGap flexWrap="wrap">
              <Typography variant="body2" sx={{ color: 'text.secondary' }}>
                {t('settings.paymentPanel.privateKeyStatus')}
              </Typography>
              <Chip
                size="small"
                color={secret.hasPrivateKey ? 'success' : 'default'}
                label={
                  secret.hasPrivateKey ? t('settings.paymentPanel.status.configured') : t('settings.paymentPanel.status.notConfigured')
                }
              />
              {secret.hasPrivateKey && secret.maskedPrivateKey && (
                <Typography variant="caption" sx={{ color: 'text.secondary' }}>
                  {t('settings.paymentPanel.status.savedPrivateKey', { key: secret.maskedPrivateKey })}
                </Typography>
              )}
            </Stack>

            <Box sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', sm: '1fr 1fr' }, gap: 2 }}>
              <TextField
                label={t('settings.paymentPanel.fields.apiUrl')}
                value={form.apiUrl}
                onChange={(e) => setField('apiUrl', e.target.value)}
                size="small"
                fullWidth
                placeholder="https://pay.example.com/"
              />
              <TextField
                label={t('settings.paymentPanel.fields.pid')}
                value={form.pid}
                onChange={(e) => setField('pid', e.target.value)}
                size="small"
                fullWidth
              />
            </Box>

            <TextField
              label={t('settings.paymentPanel.fields.merchantPrivateKey')}
              type="password"
              value={form.merchantPrivateKey}
              onChange={(e) => setField('merchantPrivateKey', e.target.value)}
              size="small"
              fullWidth
              autoComplete="new-password"
              placeholder={
                secret.hasPrivateKey ? t('settings.paymentPanel.fields.keepPrivateKey') : t('settings.paymentPanel.fields.enterPrivateKey')
              }
              helperText={t('settings.paymentPanel.fields.merchantPrivateKeyHelper')}
            />

            <TextField
              label={t('settings.paymentPanel.fields.platformPublicKey')}
              value={form.platformPublicKey}
              onChange={(e) => setField('platformPublicKey', e.target.value)}
              size="small"
              fullWidth
              multiline
              minRows={2}
            />

            <Box sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', sm: '1fr 1fr' }, gap: 2 }}>
              <TextField
                label={t('settings.paymentPanel.fields.publicBaseUrl')}
                value={form.publicBaseUrl}
                onChange={(e) => setField('publicBaseUrl', e.target.value)}
                size="small"
                fullWidth
                placeholder="https://sub.example.com"
              />
              <TextField
                label={t('settings.paymentPanel.fields.paymentType')}
                value={form.paymentType}
                onChange={(e) => setField('paymentType', e.target.value)}
                size="small"
                fullWidth
                helperText={t('settings.paymentPanel.fields.paymentTypeHelper')}
              />
            </Box>

            <Box>
              <Button variant="contained" startIcon={<SaveIcon />} onClick={handleSave} disabled={saving}>
                {saving ? t('common.saving') : t('common.save')}
              </Button>
            </Box>
          </Stack>
        )}
      </CardContent>
    </Card>
  );
}
