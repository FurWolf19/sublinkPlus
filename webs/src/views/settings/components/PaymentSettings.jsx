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

import AddIcon from '@mui/icons-material/Add';
import CreditCardIcon from '@mui/icons-material/CreditCard';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import RefreshIcon from '@mui/icons-material/Refresh';
import SaveIcon from '@mui/icons-material/Save';

import {
  MAX_PAYMENT_METHODS,
  PAYMENT_METHOD_PRESETS,
  paymentMethodsFromSettings,
  paymentMethodsPayload,
  validatePaymentMethods
} from 'utils/paymentMethods';

import { getPaymentSettings, updatePaymentSettings } from 'api/settings';

const EMPTY_FORM = {
  apiUrl: '',
  pid: '',
  merchantPrivateKey: '',
  platformPublicKey: '',
  publicBaseUrl: '',
  paymentType: '',
  paymentMethods: []
};

const NO_METHOD_ERROR = { error: null, index: -1 };

export default function PaymentSettings({ showMessage }) {
  const { t } = useTranslation();
  const [form, setForm] = useState(EMPTY_FORM);
  const [secret, setSecret] = useState({ hasPrivateKey: false, maskedPrivateKey: '' });
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [methodError, setMethodError] = useState(NO_METHOD_ERROR);

  const applySettings = (data = {}) => {
    setForm({
      apiUrl: data.api_url || '',
      pid: data.pid || '',
      merchantPrivateKey: '',
      platformPublicKey: data.platform_public_key || '',
      publicBaseUrl: data.public_base_url || '',
      paymentType: data.payment_type || '',
      paymentMethods: paymentMethodsFromSettings(data)
    });
    setMethodError(NO_METHOD_ERROR);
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

  const setMethodField = (index, field, value) => {
    setMethodError(NO_METHOD_ERROR);
    setForm((prev) => ({
      ...prev,
      paymentMethods: prev.paymentMethods.map((method, idx) => (idx === index ? { ...method, [field]: value } : method))
    }));
  };

  const addMethod = () => {
    setMethodError(NO_METHOD_ERROR);
    setForm((prev) =>
      prev.paymentMethods.length >= MAX_PAYMENT_METHODS
        ? prev
        : { ...prev, paymentMethods: [...prev.paymentMethods, { type: '', label: '' }] }
    );
  };

  const removeMethod = (index) => {
    setMethodError(NO_METHOD_ERROR);
    setForm((prev) => ({ ...prev, paymentMethods: prev.paymentMethods.filter((_, idx) => idx !== index) }));
  };

  const addPreset = (preset) => {
    setMethodError(NO_METHOD_ERROR);
    setForm((prev) => {
      const exists = prev.paymentMethods.some((method) => method.type.trim() === preset.type);
      if (exists || prev.paymentMethods.length >= MAX_PAYMENT_METHODS) return prev;
      return { ...prev, paymentMethods: [...prev.paymentMethods, { type: preset.type, label: t(preset.labelKey) }] };
    });
  };

  const methodErrorMessage = (error) => {
    switch (error) {
      case 'limit':
        return t('settings.paymentPanel.methods.limitError');
      case 'type':
        return t('settings.paymentPanel.methods.typeError');
      case 'duplicate':
        return t('settings.paymentPanel.methods.duplicateError');
      case 'label':
        return t('settings.paymentPanel.methods.labelError');
      default:
        return t('settings.paymentPanel.messages.invalidMethods');
    }
  };

  const methodFieldError = (index, field) => {
    if (methodError.index !== index) return { error: false, helperText: undefined };
    if (field === 'type') {
      if (methodError.error === 'type' || methodError.error === 'duplicate' || methodError.error === 'limit') {
        return { error: true, helperText: methodErrorMessage(methodError.error) };
      }
    }
    if (field === 'label' && methodError.error === 'label') {
      return { error: true, helperText: methodErrorMessage(methodError.error) };
    }
    return { error: false, helperText: undefined };
  };

  const handleSave = async () => {
    const validation = validatePaymentMethods(form.paymentMethods);
    if (!validation.valid) {
      setMethodError(validation);
      showMessage(t('settings.paymentPanel.messages.invalidMethods'), 'error');
      return;
    }
    setMethodError(NO_METHOD_ERROR);
    setSaving(true);
    try {
      await updatePaymentSettings({
        api_url: form.apiUrl.trim(),
        pid: form.pid.trim(),
        merchant_private_key: form.merchantPrivateKey.trim(),
        platform_public_key: form.platformPublicKey.trim(),
        public_base_url: form.publicBaseUrl.trim(),
        payment_type: form.paymentType.trim(),
        payment_methods: paymentMethodsPayload(form.paymentMethods)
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
                helperText={t('settings.paymentPanel.fields.paymentTypeLegacyHelper')}
              />
            </Box>

            <Box sx={{ p: 2, border: 1, borderColor: 'divider', borderRadius: 1 }}>
              <Stack spacing={1.5}>
                <Box>
                  <Typography variant="subtitle2">{t('settings.paymentPanel.fields.paymentMethods')}</Typography>
                  <Typography variant="caption" sx={{ color: 'text.secondary' }}>
                    {t('settings.paymentPanel.fields.paymentMethodsHelper')}
                  </Typography>
                </Box>

                {methodError.error && (
                  <Alert severity="error" variant="outlined">
                    {methodErrorMessage(methodError.error)}
                  </Alert>
                )}

                <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap" alignItems="center">
                  {PAYMENT_METHOD_PRESETS.map((preset) => {
                    const exists = form.paymentMethods.some((method) => method.type.trim() === preset.type);
                    return (
                      <Button
                        key={preset.type}
                        type="button"
                        size="small"
                        variant="outlined"
                        disabled={exists || saving || form.paymentMethods.length >= MAX_PAYMENT_METHODS}
                        onClick={() => addPreset(preset)}
                        sx={{ minHeight: 44 }}
                      >
                        {t(preset.labelKey)}
                      </Button>
                    );
                  })}
                  <Typography variant="caption" sx={{ color: 'text.secondary' }}>
                    {t('settings.paymentPanel.presets.hint')}
                  </Typography>
                </Stack>

                {form.paymentMethods.length === 0 && (
                  <Typography variant="body2" sx={{ color: 'text.secondary' }}>
                    {t('settings.paymentPanel.methods.empty')}
                  </Typography>
                )}

                {form.paymentMethods.map((method, index) => {
                  const typeState = methodFieldError(index, 'type');
                  const labelState = methodFieldError(index, 'label');
                  const removeLabel = t('settings.paymentPanel.methods.remove', { index: index + 1 });
                  return (
                    <Box
                      key={index}
                      sx={{
                        display: 'grid',
                        gridTemplateColumns: { xs: '1fr', sm: 'minmax(0, 240px) minmax(0, 1fr) auto' },
                        gap: 1,
                        alignItems: 'start'
                      }}
                    >
                      <TextField
                        label={t('settings.paymentPanel.methods.typeLabel')}
                        value={method.type}
                        onChange={(e) => setMethodField(index, 'type', e.target.value)}
                        size="small"
                        fullWidth
                        error={typeState.error}
                        helperText={typeState.helperText}
                      />
                      <TextField
                        label={t('settings.paymentPanel.methods.labelLabel')}
                        value={method.label}
                        onChange={(e) => setMethodField(index, 'label', e.target.value)}
                        size="small"
                        fullWidth
                        error={labelState.error}
                        helperText={labelState.helperText}
                      />
                      <Tooltip title={removeLabel}>
                        <IconButton
                          type="button"
                          aria-label={removeLabel}
                          onClick={() => removeMethod(index)}
                          disabled={saving}
                          sx={{ minWidth: 44, minHeight: 44 }}
                        >
                          <DeleteOutlineIcon />
                        </IconButton>
                      </Tooltip>
                    </Box>
                  );
                })}

                <Box sx={{ display: 'flex', alignItems: 'center', gap: 1, flexWrap: 'wrap' }}>
                  <Button
                    type="button"
                    variant="outlined"
                    startIcon={<AddIcon />}
                    onClick={addMethod}
                    disabled={saving || form.paymentMethods.length >= MAX_PAYMENT_METHODS}
                    sx={{ minHeight: 44 }}
                  >
                    {t('settings.paymentPanel.methods.add')}
                  </Button>
                  {form.paymentMethods.length >= MAX_PAYMENT_METHODS && (
                    <Typography variant="caption" sx={{ color: 'text.secondary' }}>
                      {t('settings.paymentPanel.methods.limit')}
                    </Typography>
                  )}
                </Box>
              </Stack>
            </Box>

            <Box>
              <Button variant="contained" startIcon={<SaveIcon />} onClick={handleSave} disabled={saving} sx={{ minHeight: 44 }}>
                {saving ? t('common.saving') : t('common.save')}
              </Button>
            </Box>
          </Stack>
        )}
      </CardContent>
    </Card>
  );
}
