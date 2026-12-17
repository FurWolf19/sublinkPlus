import { IconCoffee, IconGift, IconHeart } from '@tabler/icons-react';
import donationData from './donationLinks.json';

const donationIcons = {
  coffee: <IconCoffee size={18} />,
  gift: <IconGift size={18} />,
  heart: <IconHeart size={18} />
};

export const donationConfig = {
  ...donationData,
  headerIcon: donationIcons[donationData.headerIcon] || donationIcons.coffee,
  links: donationData.links.map((item) => ({
    ...item,
    icon: donationIcons[item.icon] || donationIcons.coffee
  }))
};
