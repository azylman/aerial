import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { createRef } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { Avatar } from './Avatar';

afterEach(cleanup);

describe('Avatar', () => {
  it('renders an image with default md circle styling and forwards ref', () => {
    const ref = createRef<HTMLSpanElement>();
    render(<Avatar ref={ref} src="https://example.com/a.png" alt="Jane Doe" className="custom-avatar" />);
    const el = ref.current;
    expect(el?.getAttribute('data-slot')).toBe('avatar');
    expect(el?.getAttribute('data-size')).toBe('md');
    expect(el?.getAttribute('data-shape')).toBe('circle');
    expect(el?.getAttribute('data-state')).toBe('image');
    expect(el?.getAttribute('role')).toBeNull();
    expect(el?.className).toContain('size-10');
    expect(el?.className).toContain('rounded-full');
    expect(el?.className).toContain('overflow-hidden');
    expect(el?.className).toContain('border-border');
    expect(el?.className).toContain('custom-avatar');

    const img = screen.getByRole('img', { name: 'Jane Doe' });
    expect(img.getAttribute('src')).toBe('https://example.com/a.png');
  });

  it('falls back to initials when src is omitted or fails to load, and recovers on new src', () => {
    const { rerender } = render(<Avatar src="https://example.com/broken.png" alt="Jane Doe" />);
    const img = screen.getByRole('img', { name: 'Jane Doe' });
    fireEvent.error(img);

    const fallbackEl = screen.getByRole('img', { name: 'Jane Doe' });
    expect(fallbackEl.getAttribute('data-state')).toBe('fallback');
    expect(fallbackEl.textContent).toBe('JD');

    rerender(<Avatar src="https://example.com/fixed.png" alt="Jane Doe" />);
    const recoveredImg = screen.getByRole('img', { name: 'Jane Doe' });
    expect(recoveredImg.tagName).toBe('IMG');
    expect(recoveredImg.getAttribute('src')).toBe('https://example.com/fixed.png');
  });

  it('renders single-word, empty-alt, and custom fallback content', () => {
    render(
      <>
        <Avatar alt="Aerial" size="xs" shape="rounded" data-testid="single" />
        <Avatar alt="   " size="sm" data-testid="empty" />
        <Avatar alt="Bot" fallback={<span>B*</span>} size="lg" data-testid="custom" />
        <Avatar alt="Blank" fallback={null} data-testid="null-fb" />
      </>,
    );
    const single = screen.getByTestId('single');
    expect(single.textContent).toBe('A');
    expect(single.className).toContain('size-6');
    expect(single.className).toContain('rounded-lg');

    const empty = screen.getByTestId('empty');
    expect(empty.textContent).toBe('');
    expect(empty.className).toContain('size-8');

    const custom = screen.getByTestId('custom');
    expect(custom.textContent).toBe('B*');
    expect(custom.className).toContain('size-12');

    const nullFb = screen.getByTestId('null-fb');
    expect(nullFb.textContent).toBe('');
  });
});
