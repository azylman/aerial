import { BrandMark as UiBrandMark, type BrandMarkProps } from '@aerial/ui';
import { memo } from 'react';

/** Aerial tile mark shared by the standalone Startpage shell and the Console header. */
export const BrandMark = memo(function BrandMark({ size = 'sm', ...props }: BrandMarkProps) {
  return <UiBrandMark size={size} {...props} />;
});
