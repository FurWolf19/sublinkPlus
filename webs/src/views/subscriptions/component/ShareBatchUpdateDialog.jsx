import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import Dialog from '@mui/material/Dialog';
import DialogTitle from '@mui/material/DialogTitle';
import DialogContent from '@mui/material/DialogContent';
import DialogActions from '@mui/material/DialogActions';
import Button from '@mui/material/Button';
import TextField from '@mui/material/TextField';
import FormControl from '@mui/material/FormControl';
import InputLabel from '@mui/material/InputLabel';
import Select from '@mui/material/Select';
import MenuItem from '@mui/material/MenuItem';
import Stack from '@mui/material/Stack';
import Box from '@mui/material/Box';
import Typography from '@mui/material/Typography';
import Alert from '@mui/material/Alert';
import RadioGroup from '@mui/material/RadioGroup';
import Radio from '@mui/material/Radio';
import FormControlLabel from '@mui/material/FormControlLabel';

import DevicePolicyFields, { validDeviceLimit } from './DevicePolicyFields';
import { getAffectedShares } from './shareBatchUpdate';
import { BILLING_MODE_PAID } from 'utils/billing';

const EXPIRE_TYPE_NEVER = 0;
const EXPIRE_TYPE_DAYS = 1;
const EXPIRE_TYPE_DATETIME = 2;

const initialFormData = () => ({
  expireType: 'keep',
  expireDays: 30,
  expireAt: '',
  deviceAction: 'keep',
  maxDevices: 0,
  enableAction: 'keep'
});

export default function ShareBatchUpdateDialog({ open, mode, shares, onClose, onSubmit, results = [], busy = false }) {
  const { t } = useTranslation();

  const [formData, setFormData] = useState(initialFormData);

  const [errors, setErrors] = useState({});
  useEffect(() => {
    if (open) {
      setFormData(initialFormData());
      setErrors({});
    }
  }, [open, mode]);

  const unchanged =
    (mode === 'expire' && formData.expireType === 'keep') ||
    (mode === 'devices' && formData.deviceAction === 'keep') ||
    (mode === 'enabled' && formData.enableAction === 'keep');
  const failures = results.filter((result) => !result.success);

  // 计算启用/禁用状态统计
  const enabledStats = {
    enabled: shares.filter((s) => s.enabled).length,
    disabled: shares.filter((s) => !s.enabled).length
  };

  const hasLegacy = shares.some((s) => s.is_legacy);
  const paidCount = shares.filter((share) => share.billing_mode === BILLING_MODE_PAID).length;
  const freeCount = shares.length - paidCount;
  const allPaid = shares.length > 0 && paidCount === shares.length;
  const mixedBilling = paidCount > 0 && freeCount > 0;
  const expireDisabled = busy || (mode === 'expire' && allPaid);

  const handleChange = (field, value) => {
    setFormData((prev) => ({ ...prev, [field]: value }));
    setErrors((prev) => ({ ...prev, [field]: null }));
  };

  const validate = () => {
    const newErrors = {};
    if (mode === 'devices' && formData.deviceAction === 'set' && !validDeviceLimit(formData.maxDevices)) {
      newErrors.maxDevices = t('subscriptions.devices.limitHelp');
    }

    if (mode === 'expire') {
      if (formData.expireType === EXPIRE_TYPE_DAYS && formData.expireDays <= 0) {
        newErrors.expireDays = t('subscriptions.share.batch.expireDaysInvalid');
      }

      if (formData.expireType === EXPIRE_TYPE_DATETIME && !formData.expireAt) {
        newErrors.expireAt = t('subscriptions.share.batch.expireDateRequired');
      }
    }

    setErrors(newErrors);
    return Object.keys(newErrors).length === 0;
  };

  const handleSubmit = () => {
    if (busy || unchanged || shares.length === 0 || !validate()) return;

    if (mode === 'expire') {
      const submitData = {
        expireType: formData.expireType,
        expireDays: formData.expireDays,
        expireAt: formData.expireAt
      };
      onSubmit(submitData);
    } else if (mode === 'devices') {
      onSubmit({ maxDevices: formData.maxDevices });
    } else if (mode === 'enabled') {
      onSubmit({ action: formData.enableAction });
    }
  };

  const handleClose = () => {
    if (busy) return;
    setFormData(initialFormData());
    setErrors({});
    onClose();
  };

  // 过期批量更新只作用于免费分享，列表只展示实际生效的分享。
  const affectedShares = getAffectedShares(mode, shares);
  const affectedNames = affectedShares.slice(0, 5).map((s) => s.name);
  const moreCount = affectedShares.length - 5;

  return (
    <Dialog open={open} onClose={handleClose} maxWidth="sm" fullWidth>
      <DialogTitle>
        {mode === 'devices'
          ? t('subscriptions.devices.batch')
          : mode === 'expire'
            ? t('subscriptions.share.batch.updateExpire')
            : t('subscriptions.share.batch.toggleEnabled')}
      </DialogTitle>
      <DialogContent>
        <Stack spacing={3} sx={{ mt: 1 }}>
          {/* 显示受影响的分享数量 */}
          <Alert severity="info">
            {mode === 'devices'
              ? t('subscriptions.devices.batchHelp')
              : mode === 'expire'
                ? allPaid
                  ? t('subscriptions.share.batch.paidExpireAll')
                  : t('subscriptions.share.batch.willUpdateExpire', { count: mixedBilling ? freeCount : shares.length })
                : t('subscriptions.share.batch.willUpdateEnabled', { count: shares.length })}
          </Alert>

          {failures.length > 0 && (
            <Alert severity="warning">
              {t('subscriptions.share.batch.partialResult', { success: results.length - failures.length, failed: failures.length })}
              {failures.map((result) => (
                <Typography key={result.id} variant="body2" sx={{ overflowWrap: 'anywhere' }}>
                  {shares.find((share) => share.id === result.id)?.name || `#${result.id}`}: {result.error}
                </Typography>
              ))}
            </Alert>
          )}

          {/* 全付费的过期策略不生效，不列出实际不会更新的分享 */}
          {!(mode === 'expire' && allPaid) && (
            <Box>
              <Typography variant="caption" color="textSecondary" gutterBottom>
                {t('subscriptions.share.batch.affectedShares')}:
              </Typography>
              <Typography variant="body2">
                {affectedNames.join(', ')}
                {moreCount > 0 && ` (+${moreCount} ${t('common.more')})`}
              </Typography>
            </Box>
          )}

          {/* 付费分享的过期策略由 paid_until 决定，批量更新会被后端清空。 */}
          {mode === 'expire' && mixedBilling && <Alert severity="warning">{t('subscriptions.share.batch.paidExpireMixed')}</Alert>}

          {/* Legacy 警告 */}
          {hasLegacy && <Alert severity="warning">{t('subscriptions.share.batch.legacyWarning')}</Alert>}

          {mode === 'devices' && (
            <Stack spacing={2}>
              <FormControl fullWidth disabled={busy}>
                <InputLabel>{t('subscriptions.devices.limit')}</InputLabel>
                <Select
                  value={formData.deviceAction}
                  label={t('subscriptions.devices.limit')}
                  onChange={(e) => handleChange('deviceAction', e.target.value)}
                >
                  <MenuItem value="keep">{t('subscriptions.share.batch.keepUnchanged')}</MenuItem>
                  <MenuItem value="set">{t('subscriptions.devices.changeLimit')}</MenuItem>
                </Select>
              </FormControl>
              {formData.deviceAction === 'set' && (
                <DevicePolicyFields maxDevices={formData.maxDevices} onChange={(patch) => setFormData((prev) => ({ ...prev, ...patch }))} />
              )}
            </Stack>
          )}
          {/* 模式：更新过期设置 */}
          {mode === 'expire' && (
            <>
              <FormControl fullWidth disabled={expireDisabled}>
                <InputLabel>{t('subscriptions.share.form.expireType')}</InputLabel>
                <Select
                  value={formData.expireType}
                  label={t('subscriptions.share.form.expireType')}
                  onChange={(e) => handleChange('expireType', e.target.value)}
                >
                  <MenuItem value="keep">{t('subscriptions.share.batch.keepUnchanged')}</MenuItem>
                  <MenuItem value={EXPIRE_TYPE_NEVER}>{t('subscriptions.share.form.expireTypeNever')}</MenuItem>
                  <MenuItem value={EXPIRE_TYPE_DAYS}>{t('subscriptions.share.form.expireTypeDays')}</MenuItem>
                  <MenuItem value={EXPIRE_TYPE_DATETIME}>{t('subscriptions.share.form.expireTypeDateTime')}</MenuItem>
                </Select>
              </FormControl>

              {formData.expireType === EXPIRE_TYPE_DAYS && (
                <TextField
                  label={t('subscriptions.share.form.expireDays')}
                  type="number"
                  value={formData.expireDays}
                  onChange={(e) => handleChange('expireDays', parseInt(e.target.value) || 0)}
                  error={!!errors.expireDays}
                  helperText={errors.expireDays}
                  inputProps={{ min: 1 }}
                  disabled={expireDisabled}
                  fullWidth
                />
              )}

              {formData.expireType === EXPIRE_TYPE_DATETIME && (
                <TextField
                  label={t('subscriptions.share.form.expireAt')}
                  type="datetime-local"
                  value={formData.expireAt}
                  onChange={(e) => handleChange('expireAt', e.target.value)}
                  error={!!errors.expireAt}
                  helperText={errors.expireAt}
                  disabled={expireDisabled}
                  fullWidth
                />
              )}
            </>
          )}

          {/* 模式：切换启用状态 */}
          {mode === 'enabled' && (
            <>
              <Box>
                <Typography variant="body2" color="textSecondary" gutterBottom>
                  {t('subscriptions.share.batch.currentState', { enabled: enabledStats.enabled, disabled: enabledStats.disabled })}
                </Typography>
              </Box>

              <FormControl component="fieldset" disabled={busy}>
                <RadioGroup value={formData.enableAction} onChange={(e) => handleChange('enableAction', e.target.value)}>
                  <FormControlLabel value="keep" control={<Radio />} label={t('subscriptions.share.batch.keepUnchanged')} />
                  <FormControlLabel value="enable" control={<Radio />} label={t('subscriptions.share.batch.enableAll')} />
                  <FormControlLabel value="disable" control={<Radio />} label={t('subscriptions.share.batch.disableAll')} />
                  <FormControlLabel value="toggle" control={<Radio />} label={t('subscriptions.share.batch.toggleEach')} />
                </RadioGroup>
              </FormControl>
            </>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={handleClose} disabled={busy}>
          {t('common.cancel')}
        </Button>
        <Button
          onClick={handleSubmit}
          variant="contained"
          color="primary"
          disabled={busy || unchanged || shares.length === 0 || (mode === 'expire' && allPaid)}
        >
          {t('common.confirm')}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
