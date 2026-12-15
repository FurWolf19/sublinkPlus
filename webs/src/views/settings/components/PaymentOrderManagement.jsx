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
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import FormControl from '@mui/material/FormControl';
import IconButton from '@mui/material/IconButton';
import InputLabel from '@mui/material/InputLabel';
import MenuItem from '@mui/material/MenuItem';
import Select from '@mui/material/Select';
import Stack from '@mui/material/Stack';
import TablePagination from '@mui/material/TablePagination';
import TextField from '@mui/material/TextField';
import Tooltip from '@mui/material/Tooltip';
import Typography from '@mui/material/Typography';

import AutorenewIcon from '@mui/icons-material/Autorenew';
import CancelIcon from '@mui/icons-material/Cancel';
import CheckCircleIcon from '@mui/icons-material/CheckCircle';
import ReceiptLongIcon from '@mui/icons-material/ReceiptLong';
import RefreshIcon from '@mui/icons-material/Refresh';
import SearchIcon from '@mui/icons-material/Search';

import { formatDateTime } from 'i18n/locales';
import { closeOrder, getOrders, markOrderPaid, renewOrder } from 'api/orders';
import { BILLING_MODE_PAID, centsToYuan, daysToSeconds, secondsToDays, validateShareBillingForm, yuanToCents } from 'utils/billing';

const PAGE_SIZE_OPTIONS = [10, 20, 50];
const STATUS_OPTIONS = ['pending', 'paid', 'closed'];
const EMPTY_FILTERS = { shareId: '', status: '' };

const statusColor = (status) => {
  if (status === 'pending') return 'warning';
  if (status === 'paid') return 'success';
  return 'default';
};

function OrderField({ label, value }) {
  return (
    <Box>
      <Typography variant="caption" sx={{ color: 'text.secondary' }}>
        {label}
      </Typography>
      <Typography variant="body2">{value || '—'}</Typography>
    </Box>
  );
}

export default function PaymentOrderManagement({ showMessage }) {
  const { t, i18n } = useTranslation();
  const language = i18n.resolvedLanguage || i18n.language;

  const [draftFilters, setDraftFilters] = useState(EMPTY_FILTERS);
  const [appliedFilters, setAppliedFilters] = useState(EMPTY_FILTERS);
  const [shareIdError, setShareIdError] = useState('');
  const [refreshKey, setRefreshKey] = useState(0);

  const [orders, setOrders] = useState([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(20);
  const [loading, setLoading] = useState(false);
  const [loadError, setLoadError] = useState('');

  const [renewTarget, setRenewTarget] = useState(null);
  const [renewForm, setRenewForm] = useState({ price: '', days: '', note: '' });
  const [renewErrors, setRenewErrors] = useState({});
  const [renewError, setRenewError] = useState('');
  const [renewBusy, setRenewBusy] = useState(false);

  const [confirmTarget, setConfirmTarget] = useState(null);
  const [confirmNote, setConfirmNote] = useState('');
  const [confirmNoteError, setConfirmNoteError] = useState('');
  const [confirmError, setConfirmError] = useState('');
  const [confirmBusy, setConfirmBusy] = useState(false);

  const [closeTarget, setCloseTarget] = useState(null);
  const [closeError, setCloseError] = useState('');
  const [closeBusy, setCloseBusy] = useState(false);

  const fetchOrders = useCallback(async () => {
    setLoading(true);
    setLoadError('');
    try {
      const params = { page: page + 1, page_size: pageSize };
      if (appliedFilters.shareId) params.share_id = Number(appliedFilters.shareId);
      if (appliedFilters.status) params.status = appliedFilters.status;
      const response = await getOrders(params);
      const data = response.data || {};
      setOrders(Array.isArray(data.list) ? data.list : []);
      setTotal(Number(data.total) || 0);
    } catch (error) {
      setLoadError(error.response?.data?.msg || error.message);
      setOrders([]);
      setTotal(0);
    } finally {
      setLoading(false);
    }
  }, [appliedFilters.shareId, appliedFilters.status, page, pageSize]);

  useEffect(() => {
    fetchOrders();
  }, [fetchOrders, refreshKey]);

  const statusLabel = (status) => t(`settings.paymentOrders.status.${status}`, { defaultValue: status });
  const sourceLabel = (source) => t(`settings.paymentOrders.source.${source}`, { defaultValue: source });
  const formatOrderTime = (value) => (value ? formatDateTime(value, language) : '');

  const handleSearch = () => {
    const shareId = draftFilters.shareId.trim();
    if (shareId && !/^\d+$/.test(shareId)) {
      setShareIdError(t('settings.paymentOrders.filters.shareIdInvalid'));
      return;
    }
    setShareIdError('');
    setPage(0);
    setAppliedFilters({ shareId, status: draftFilters.status });
    setRefreshKey((key) => key + 1);
  };

  const handleReset = () => {
    setDraftFilters(EMPTY_FILTERS);
    setAppliedFilters(EMPTY_FILTERS);
    setShareIdError('');
    setPage(0);
    setRefreshKey((key) => key + 1);
  };

  const openRenew = (order) => {
    setRenewTarget(order);
    setRenewForm({
      price: order.amount_cents > 0 ? centsToYuan(order.amount_cents) : '',
      days: order.duration_seconds > 0 ? String(secondsToDays(order.duration_seconds)) : '',
      note: ''
    });
    setRenewErrors({});
    setRenewError('');
  };

  const handleRenew = async () => {
    const validation = validateShareBillingForm({
      billingMode: BILLING_MODE_PAID,
      priceYuan: renewForm.price,
      durationDays: renewForm.days
    });
    const nextErrors = {};
    if (validation.price) nextErrors.price = t(`subscriptions.share.billing.errors.${validation.price}`);
    if (validation.duration) nextErrors.duration = t(`subscriptions.share.billing.errors.${validation.duration}`);
    if (Object.keys(nextErrors).length > 0) {
      setRenewErrors(nextErrors);
      return;
    }
    setRenewErrors({});
    setRenewError('');
    setRenewBusy(true);
    try {
      await renewOrder({
        share_id: renewTarget.share_id,
        price_cents: yuanToCents(renewForm.price),
        duration_seconds: daysToSeconds(renewForm.days),
        note: renewForm.note.trim()
      });
      showMessage(t('settings.paymentOrders.renewDialog.success'));
      setRenewTarget(null);
      setRefreshKey((key) => key + 1);
    } catch (error) {
      const message = error.response?.data?.msg || error.message;
      setRenewError(message);
      showMessage(t('settings.paymentOrders.renewDialog.failed', { message }), 'error');
    } finally {
      setRenewBusy(false);
    }
  };

  const openConfirm = (order) => {
    setConfirmTarget(order);
    setConfirmNote('');
    setConfirmNoteError('');
    setConfirmError('');
  };

  const handleMarkPaid = async () => {
    const note = confirmNote.trim();
    if (!note) {
      setConfirmNoteError(t('settings.paymentOrders.markPaidDialog.noteRequired'));
      return;
    }
    setConfirmNoteError('');
    setConfirmError('');
    setConfirmBusy(true);
    try {
      await markOrderPaid(confirmTarget.id, note);
      showMessage(t('settings.paymentOrders.markPaidDialog.success'));
      setConfirmTarget(null);
      setRefreshKey((key) => key + 1);
    } catch (error) {
      const message = error.response?.data?.msg || error.message;
      setConfirmError(message);
      showMessage(t('settings.paymentOrders.markPaidDialog.failed', { message }), 'error');
    } finally {
      setConfirmBusy(false);
    }
  };

  const openClose = (order) => {
    setCloseTarget(order);
    setCloseError('');
  };

  const handleClose = async () => {
    setCloseError('');
    setCloseBusy(true);
    try {
      await closeOrder(closeTarget.id);
      showMessage(t('settings.paymentOrders.closeDialog.success'));
      setCloseTarget(null);
      setRefreshKey((key) => key + 1);
    } catch (error) {
      const message = error.response?.data?.msg || error.message;
      setCloseError(message);
      showMessage(t('settings.paymentOrders.closeDialog.failed', { message }), 'error');
    } finally {
      setCloseBusy(false);
    }
  };

  const renderOrder = (order) => (
    <Card variant="outlined" key={order.id}>
      <CardContent>
        <Stack spacing={1.5}>
          <Stack direction="row" spacing={1} justifyContent="space-between" alignItems="flex-start" useFlexGap flexWrap="wrap">
            <Box sx={{ minWidth: 0 }}>
              <Typography variant="subtitle2" sx={{ overflowWrap: 'anywhere' }}>
                {order.out_trade_no}
              </Typography>
              <Typography variant="caption" sx={{ color: 'text.secondary' }}>
                {t('settings.paymentOrders.orderMeta', { id: order.id, shareId: order.share_id })}
              </Typography>
            </Box>
            <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap">
              <Chip size="small" color={statusColor(order.status)} label={statusLabel(order.status)} />
              <Chip size="small" variant="outlined" label={sourceLabel(order.source)} />
            </Stack>
          </Stack>

          <Box sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', sm: 'repeat(2, 1fr)', md: 'repeat(3, 1fr)' }, gap: 1.5 }}>
            <OrderField
              label={t('settings.paymentOrders.fields.amount')}
              value={t('settings.paymentOrders.amountValue', { amount: centsToYuan(order.amount_cents) })}
            />
            <OrderField
              label={t('settings.paymentOrders.fields.duration')}
              value={t('settings.paymentOrders.durationValue', { count: secondsToDays(order.duration_seconds) })}
            />
            <OrderField label={t('settings.paymentOrders.fields.createdAt')} value={formatOrderTime(order.created_at)} />
            <OrderField label={t('settings.paymentOrders.fields.paidAt')} value={formatOrderTime(order.paid_at)} />
            <OrderField label={t('settings.paymentOrders.fields.expiresAt')} value={formatOrderTime(order.expires_at)} />
            <OrderField label={t('settings.paymentOrders.fields.note')} value={order.note} />
          </Box>

          <Stack direction="row" spacing={1} justifyContent="flex-end" useFlexGap flexWrap="wrap">
            <Button size="small" startIcon={<AutorenewIcon />} onClick={() => openRenew(order)}>
              {t('settings.paymentOrders.actions.renew')}
            </Button>
            {order.status === 'pending' && (
              <>
                <Button size="small" color="success" startIcon={<CheckCircleIcon />} onClick={() => openConfirm(order)}>
                  {t('settings.paymentOrders.actions.markPaid')}
                </Button>
                <Button size="small" color="error" startIcon={<CancelIcon />} onClick={() => openClose(order)}>
                  {t('settings.paymentOrders.actions.close')}
                </Button>
              </>
            )}
          </Stack>
        </Stack>
      </CardContent>
    </Card>
  );

  return (
    <Card variant="outlined">
      <CardHeader
        title={t('settings.paymentOrders.title')}
        subheader={t('settings.paymentOrders.subheader')}
        avatar={<ReceiptLongIcon color="primary" />}
        action={
          <Tooltip title={t('common.refresh')}>
            <IconButton type="button" onClick={() => setRefreshKey((key) => key + 1)} disabled={loading}>
              <RefreshIcon />
            </IconButton>
          </Tooltip>
        }
      />
      <CardContent>
        <Stack spacing={2}>
          <Box sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', sm: '1fr 1fr auto' }, gap: 1.5, alignItems: 'start' }}>
            <TextField
              label={t('settings.paymentOrders.filters.shareId')}
              value={draftFilters.shareId}
              onChange={(e) => {
                setDraftFilters((prev) => ({ ...prev, shareId: e.target.value }));
                setShareIdError('');
              }}
              size="small"
              fullWidth
              error={Boolean(shareIdError)}
              helperText={shareIdError}
              inputProps={{ inputMode: 'numeric' }}
            />
            <FormControl size="small" fullWidth>
              <InputLabel>{t('settings.paymentOrders.filters.status')}</InputLabel>
              <Select
                value={draftFilters.status}
                label={t('settings.paymentOrders.filters.status')}
                onChange={(e) => setDraftFilters((prev) => ({ ...prev, status: e.target.value }))}
              >
                <MenuItem value="">{t('settings.paymentOrders.filters.allStatuses')}</MenuItem>
                {STATUS_OPTIONS.map((status) => (
                  <MenuItem key={status} value={status}>
                    {statusLabel(status)}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
            <Stack direction="row" spacing={1}>
              <Button variant="contained" startIcon={<SearchIcon />} onClick={handleSearch} sx={{ minHeight: 40 }}>
                {t('settings.paymentOrders.filters.search')}
              </Button>
              <Button onClick={handleReset} sx={{ minHeight: 40 }}>
                {t('settings.paymentOrders.filters.reset')}
              </Button>
            </Stack>
          </Box>

          {loadError && (
            <Alert
              severity="error"
              action={
                <Button color="inherit" size="small" onClick={() => setRefreshKey((key) => key + 1)}>
                  {t('settings.paymentOrders.retry')}
                </Button>
              }
            >
              {t('settings.paymentOrders.loadFailed', { message: loadError })}
            </Alert>
          )}

          {loading ? (
            <Box sx={{ display: 'flex', justifyContent: 'center', py: 4 }}>
              <CircularProgress size={28} />
            </Box>
          ) : orders.length === 0 ? (
            loadError ? null : (
              <Box sx={{ py: 4, textAlign: 'center' }}>
                <Typography variant="body2" sx={{ color: 'text.secondary' }}>
                  {t('settings.paymentOrders.empty')}
                </Typography>
              </Box>
            )
          ) : (
            <Stack spacing={1.5}>{orders.map(renderOrder)}</Stack>
          )}

          <TablePagination
            component="div"
            count={total}
            page={page}
            rowsPerPage={pageSize}
            rowsPerPageOptions={PAGE_SIZE_OPTIONS}
            onPageChange={(_event, nextPage) => setPage(nextPage)}
            onRowsPerPageChange={(event) => {
              setPageSize(parseInt(event.target.value, 10));
              setPage(0);
            }}
            labelRowsPerPage={t('settings.paymentOrders.pagination.rowsPerPage')}
            labelDisplayedRows={({ from, to, count }) =>
              t('settings.paymentOrders.pagination.displayed', { from, to, count: count === -1 ? total : count })
            }
          />
        </Stack>
      </CardContent>

      <Dialog open={Boolean(renewTarget)} onClose={() => !renewBusy && setRenewTarget(null)} maxWidth="xs" fullWidth>
        <DialogTitle>{t('settings.paymentOrders.renewDialog.title')}</DialogTitle>
        <DialogContent>
          <Stack spacing={2} sx={{ mt: 1 }}>
            <Typography variant="body2" sx={{ color: 'text.secondary' }}>
              {t('settings.paymentOrders.renewDialog.subtitle', { shareId: renewTarget?.share_id ?? '' })}
            </Typography>
            {renewError && <Alert severity="error">{renewError}</Alert>}
            <TextField
              label={t('settings.paymentOrders.renewDialog.price')}
              value={renewForm.price}
              onChange={(e) => {
                const value = e.target.value;
                if (!/^\d*(\.\d{0,2})?$/.test(value)) return;
                setRenewForm((prev) => ({ ...prev, price: value }));
                setRenewErrors((prev) => ({ ...prev, price: '' }));
              }}
              size="small"
              fullWidth
              error={Boolean(renewErrors.price)}
              helperText={renewErrors.price}
              inputProps={{ inputMode: 'decimal' }}
            />
            <TextField
              label={t('settings.paymentOrders.renewDialog.duration')}
              type="number"
              value={renewForm.days}
              onChange={(e) => {
                const value = e.target.value;
                if (!/^\d*$/.test(value)) return;
                setRenewForm((prev) => ({ ...prev, days: value }));
                setRenewErrors((prev) => ({ ...prev, duration: '' }));
              }}
              size="small"
              fullWidth
              error={Boolean(renewErrors.duration)}
              helperText={renewErrors.duration}
              inputProps={{ min: 1, step: 1 }}
            />
            <TextField
              label={t('settings.paymentOrders.renewDialog.note')}
              value={renewForm.note}
              onChange={(e) => setRenewForm((prev) => ({ ...prev, note: e.target.value }))}
              size="small"
              fullWidth
              multiline
              minRows={2}
            />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setRenewTarget(null)} disabled={renewBusy}>
            {t('common.cancel')}
          </Button>
          <Button variant="contained" onClick={handleRenew} disabled={renewBusy}>
            {renewBusy ? t('common.saving') : t('settings.paymentOrders.renewDialog.submit')}
          </Button>
        </DialogActions>
      </Dialog>

      <Dialog open={Boolean(confirmTarget)} onClose={() => !confirmBusy && setConfirmTarget(null)} maxWidth="xs" fullWidth>
        <DialogTitle>{t('settings.paymentOrders.markPaidDialog.title')}</DialogTitle>
        <DialogContent>
          <Stack spacing={2} sx={{ mt: 1 }}>
            <Alert severity="warning">{t('settings.paymentOrders.markPaidDialog.warning')}</Alert>
            <Typography variant="body2" sx={{ color: 'text.secondary' }}>
              {confirmTarget?.out_trade_no}
            </Typography>
            {confirmError && <Alert severity="error">{confirmError}</Alert>}
            <TextField
              label={t('settings.paymentOrders.markPaidDialog.note')}
              value={confirmNote}
              onChange={(e) => {
                setConfirmNote(e.target.value);
                setConfirmNoteError('');
              }}
              size="small"
              fullWidth
              multiline
              minRows={2}
              required
              error={Boolean(confirmNoteError)}
              helperText={confirmNoteError}
            />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirmTarget(null)} disabled={confirmBusy}>
            {t('common.cancel')}
          </Button>
          <Button color="success" variant="contained" onClick={handleMarkPaid} disabled={confirmBusy}>
            {confirmBusy ? t('common.saving') : t('settings.paymentOrders.markPaidDialog.submit')}
          </Button>
        </DialogActions>
      </Dialog>

      <Dialog open={Boolean(closeTarget)} onClose={() => !closeBusy && setCloseTarget(null)} maxWidth="xs" fullWidth>
        <DialogTitle>{t('settings.paymentOrders.closeDialog.title')}</DialogTitle>
        <DialogContent>
          <Stack spacing={2} sx={{ mt: 1 }}>
            <Typography variant="body2">
              {t('settings.paymentOrders.closeDialog.content', { outTradeNo: closeTarget?.out_trade_no ?? '' })}
            </Typography>
            {closeError && <Alert severity="error">{closeError}</Alert>}
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setCloseTarget(null)} disabled={closeBusy}>
            {t('common.cancel')}
          </Button>
          <Button color="error" variant="contained" onClick={handleClose} disabled={closeBusy}>
            {closeBusy ? t('common.saving') : t('settings.paymentOrders.closeDialog.submit')}
          </Button>
        </DialogActions>
      </Dialog>
    </Card>
  );
}
