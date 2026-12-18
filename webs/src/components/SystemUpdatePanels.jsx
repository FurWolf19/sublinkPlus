import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import ReactMarkdown from 'react-markdown';
import useSWR from 'swr';

import { alpha, useTheme } from '@mui/material/styles';
import Box from '@mui/material/Box';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Typography from '@mui/material/Typography';
import Chip from '@mui/material/Chip';
import Divider from '@mui/material/Divider';
import Skeleton from '@mui/material/Skeleton';
import IconButton from '@mui/material/IconButton';
import Tooltip from '@mui/material/Tooltip';

import RefreshIcon from '@mui/icons-material/Refresh';
import OpenInNewIcon from '@mui/icons-material/OpenInNew';
import DescriptionOutlinedIcon from '@mui/icons-material/DescriptionOutlined';
import InboxOutlinedIcon from '@mui/icons-material/InboxOutlined';

import MainCard from 'ui-component/cards/MainCard';
import { GITHUB_RELEASES_API, RELEASE_REQUEST_OPTIONS, fetchReleaseData, getStableChangelog } from 'api/githubReleases';
import { formatDateTime } from 'i18n/locales';
import useResolvedColorScheme from 'hooks/useResolvedColorScheme';
import { getReadableTextTokens, getSurfaceTokens } from 'themes/surfaceTokens';
import { withAlpha } from 'utils/colorUtils';

const getReadableTokens = (theme, isDark) => {
  const readableTextTokens = getReadableTextTokens(theme, isDark);

  return {
    primaryText: readableTextTokens.primaryText,
    secondaryText: isDark ? withAlpha(readableTextTokens.primaryText, 0.84) : withAlpha(readableTextTokens.primaryText, 0.76),
    tertiaryText: isDark ? withAlpha(readableTextTokens.primaryText, 0.72) : readableTextTokens.tertiaryText
  };
};

const getReadablePrimaryTextColor = (theme, isDark) => getReadableTokens(theme, isDark).primaryText;
const getReadableSecondaryTextColor = (theme, isDark) => getReadableTokens(theme, isDark).secondaryText;

const getCalmSurface = (theme, accentColor, isDark) => {
  const { palette, dialogSurface, panelBorder } = getSurfaceTokens(theme, isDark);
  const darkSurfaceElevated = isDark ? withAlpha(palette.background.paper, 0.82) : dialogSurface;
  const calmSurfaceBackground = isDark ? `linear-gradient(180deg, ${darkSurfaceElevated} 0%, ${dialogSurface} 100%)` : 'none';

  return {
    backgroundColor: dialogSurface,
    backgroundImage: calmSurfaceBackground,
    border: `1px solid ${isDark ? panelBorder : alpha(accentColor, 0.12)}`,
    boxShadow: isDark
      ? `0 14px 34px ${alpha(theme.palette.common.black, 0.22)}, inset 0 1px 0 ${alpha(theme.palette.common.white, 0.04)}`
      : `0 1px 3px ${alpha(theme.palette.common.black, 0.06)}`,
    backdropFilter: isDark ? 'blur(10px)' : 'none',
    transition: 'border-color 0.2s ease, box-shadow 0.2s ease, background-color 0.2s ease',
    '&:hover': {
      borderColor: isDark ? alpha(accentColor, 0.24) : alpha(accentColor, 0.2),
      boxShadow: isDark
        ? `0 18px 42px ${alpha(theme.palette.common.black, 0.26)}, inset 0 1px 0 ${alpha(theme.palette.common.white, 0.06)}`
        : `0 4px 12px ${alpha(theme.palette.common.black, 0.08)}`
    }
  };
};

const getAccentChipSx = (theme, accentColor, isDark) => ({
  bgcolor: alpha(accentColor, isDark ? 0.18 : 0.08),
  color: isDark ? withAlpha(getReadablePrimaryTextColor(theme, isDark), 0.92) : withAlpha(accentColor, 0.92),
  border: `1px solid ${alpha(accentColor, isDark ? 0.3 : 0.2)}`,
  fontWeight: 600,
  '&:hover': {
    bgcolor: alpha(accentColor, isDark ? 0.24 : 0.12)
  }
});

const ReleaseCard = ({ release }) => {
  const theme = useTheme();
  const { isDark } = useResolvedColorScheme();
  const { t, i18n } = useTranslation();

  return (
    <Card
      sx={{
        ...getCalmSurface(theme, theme.palette.primary.main, isDark),
        mb: 2.5,
        borderRadius: 3,
        transition: 'border-color 0.2s ease, box-shadow 0.2s ease',
        '&:hover': {
          boxShadow: isDark
            ? `inset 0 1px 0 ${alpha(theme.palette.common.white, 0.06)}`
            : `0 4px 12px ${alpha(theme.palette.common.black, 0.08)}`,
          borderColor: theme.palette.primary.main
        }
      }}
    >
      <CardContent sx={{ p: 3 }}>
        <Box sx={{ display: 'flex', alignItems: 'center', gap: 2, mb: 2 }}>
          <Chip
            label={release.tag_name}
            size="small"
            sx={{ fontWeight: 700, ...getAccentChipSx(theme, theme.palette.primary.main, isDark), borderRadius: 2, px: 0.5 }}
          />
          <Typography variant="subtitle1" sx={{ fontWeight: 600, flex: 1, color: getReadablePrimaryTextColor(theme, isDark) }}>
            {release.name}
          </Typography>
          <Chip
            label={formatDateTime(release.published_at, i18n.resolvedLanguage || i18n.language, { month: 'short', day: 'numeric' })}
            size="small"
            variant="outlined"
            sx={{ borderRadius: 2 }}
          />
          <Tooltip title={t('dashboard.default.releases.viewGithub')} arrow>
            <IconButton
              size="small"
              component="a"
              href={release.html_url}
              target="_blank"
              rel="noopener noreferrer"
              sx={{
                color: theme.palette.primary.main,
                '&:hover': {
                  background: alpha(theme.palette.primary.main, 0.1)
                }
              }}
            >
              <OpenInNewIcon fontSize="small" />
            </IconButton>
          </Tooltip>
        </Box>
        <Divider sx={{ mb: 2, opacity: 0.5 }} />
        <Box
          sx={{
            '& h1, & h2, & h3': {
              fontSize: '1rem',
              fontWeight: 600,
              mt: 1.5,
              mb: 0.5,
              color: getReadablePrimaryTextColor(theme, isDark)
            },
            '& p': {
              mb: 1,
              fontSize: '0.875rem',
              lineHeight: 1.7,
              color: getReadableSecondaryTextColor(theme, isDark)
            },
            '& ul, & ol': {
              pl: 2.5,
              mb: 1
            },
            '& li': {
              fontSize: '0.875rem',
              mb: 0.5,
              color: getReadableSecondaryTextColor(theme, isDark),
              '&::marker': {
                color: theme.palette.primary.main
              }
            },
            '& code': {
              backgroundColor: isDark ? alpha(theme.palette.primary.main, 0.14) : alpha(theme.palette.primary.main, 0.1),
              color: isDark ? theme.palette.primary.light : theme.palette.primary.main,
              padding: '2px 8px',
              borderRadius: 6,
              fontSize: '0.8rem',
              fontFamily: '"JetBrains Mono", monospace'
            },
            '& pre': {
              backgroundColor: isDark ? alpha(theme.palette.background.paper, 0.52) : alpha(theme.palette.background.default, 0.78),
              padding: 2,
              borderRadius: 2,
              overflow: 'auto',
              border: `1px solid ${isDark ? alpha(theme.palette.divider, 0.9) : alpha(theme.palette.divider, 0.72)}`,
              color: getReadableSecondaryTextColor(theme, isDark),
              '& code': {
                backgroundColor: 'transparent',
                padding: 0,
                color: isDark ? alpha(theme.palette.primary.light, 0.94) : theme.palette.primary.main
              }
            },
            '& a': {
              color: theme.palette.primary.main,
              textDecoration: 'none',
              fontWeight: 500,
              '&:hover': {
                textDecoration: 'underline'
              }
            }
          }}
        >
          <ReactMarkdown>{release.body || t('dashboard.default.releases.noDescription')}</ReactMarkdown>
        </Box>
      </CardContent>
    </Card>
  );
};

export const ReleaseLogPanel = () => {
  const theme = useTheme();
  const { t } = useTranslation();
  const { isDark } = useResolvedColorScheme();
  const { data, error, isLoading, isValidating, mutate } = useSWR(GITHUB_RELEASES_API, fetchReleaseData, RELEASE_REQUEST_OPTIONS);
  const releases = useMemo(() => (data ? getStableChangelog(data) : []), [data]);

  return (
    <MainCard
      title={
        <Box sx={{ display: 'flex', alignItems: 'center', gap: 1.5 }}>
          <Box
            sx={{
              width: 36,
              height: 36,
              borderRadius: 2,
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              backgroundColor: alpha(theme.palette.secondary.main, isDark ? 0.18 : 0.1),
              border: `1px solid ${alpha(theme.palette.secondary.main, isDark ? 0.32 : 0.18)}`
            }}
          >
            <DescriptionOutlinedIcon
              fontSize="small"
              aria-hidden="true"
              sx={{ color: isDark ? theme.palette.secondary.light : theme.palette.secondary.main }}
            />
          </Box>
          <Typography variant="h4" sx={{ fontWeight: 600 }}>
            {t('dashboard.default.releases.title')}
          </Typography>
        </Box>
      }
      secondary={
        <Tooltip title={t('dashboard.default.releases.refresh')} arrow>
          <Box component="span" sx={{ display: 'inline-block' }}>
            <IconButton
              aria-label={t('dashboard.default.releases.refresh')}
              onClick={() => void mutate()}
              disabled={isValidating}
              sx={{
                '&:hover': {
                  background: alpha(theme.palette.primary.main, 0.1)
                }
              }}
            >
              <RefreshIcon />
            </IconButton>
          </Box>
        </Tooltip>
      }
      sx={{
        ...getCalmSurface(theme, theme.palette.secondary.main, isDark),
        borderRadius: 4,
        overflow: 'hidden',
        '& .MuiCardHeader-root': {
          borderBottom: `1px solid ${isDark ? alpha(theme.palette.divider, 0.9) : alpha(theme.palette.divider, 0.72)}`
        }
      }}
    >
      {isLoading ? (
        <Box>
          {[1, 2, 3].map((i) => (
            <Box key={i} sx={{ mb: 2.5 }}>
              <Skeleton
                variant="rectangular"
                height={140}
                sx={{
                  borderRadius: 3,
                  bgcolor: isDark ? alpha(theme.palette.background.paper, 0.44) : alpha(theme.palette.background.default, 0.56)
                }}
              />
            </Box>
          ))}
        </Box>
      ) : releases.length > 0 ? (
        releases.map((release) => <ReleaseCard key={release.id} release={release} />)
      ) : (
        <Box sx={{ textAlign: 'center', py: 8, px: 3 }}>
          <InboxOutlinedIcon fontSize="large" aria-hidden="true" sx={{ mb: 2, color: theme.palette.text.secondary }} />
          <Typography variant="h6" color="text.secondary" sx={{ fontWeight: 500 }}>
            {t('dashboard.default.releases.noReleases')}
          </Typography>
          {error && (
            <Typography variant="body2" color="text.secondary" sx={{ mt: 1 }}>
              {t('dashboard.default.releases.networkError')}
            </Typography>
          )}
        </Box>
      )}
    </MainCard>
  );
};
