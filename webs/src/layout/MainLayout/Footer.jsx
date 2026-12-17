import { Link as RouterLink } from 'react-router-dom';
import { useTranslation } from 'react-i18next';

// material-ui
import Link from '@mui/material/Link';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';

// project imports
// 项目主页与仓库地址统一由 api/githubReleases 提供：https://github.com/FurWolf19/sublinkPlus
import { GITHUB_BLOB_URL, GITHUB_URL } from 'api/githubReleases';

export default function Footer() {
  const { t } = useTranslation();

  return (
    <Stack direction="row" sx={{ alignItems: 'center', justifyContent: 'space-between', pt: 3, mt: 'auto' }}>
      <Typography variant="caption" sx={{ minWidth: 0, overflowWrap: 'anywhere' }}>
        &copy;{' '}
        <Typography component={RouterLink} to={GITHUB_URL} target="_blank" sx={{ textDecoration: 'none', color: 'primary.main' }}>
          SublinkPlus
        </Typography>
      </Typography>
      <Stack direction="row" sx={{ gap: 1.5, alignItems: 'center', justifyContent: 'space-between' }}>
        <Link component={RouterLink} to={GITHUB_URL} underline="hover" target="_blank" variant="caption" color="text.primary">
          GitHub
        </Link>
        <Link
          component={RouterLink}
          to={`${GITHUB_BLOB_URL}/LICENSE`}
          underline="hover"
          target="_blank"
          variant="caption"
          color="text.primary"
        >
          {t('footer.license')}
        </Link>
        <Link component={RouterLink} to={`${GITHUB_URL}/issues`} underline="hover" target="_blank" variant="caption" color="text.primary">
          {t('footer.feedback')}
        </Link>
      </Stack>
    </Stack>
  );
}
