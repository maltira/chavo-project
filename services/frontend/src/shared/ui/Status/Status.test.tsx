import { fireEvent, render, screen } from '@testing-library/react'

import { Status } from './index'

const base = { icon: 'moon', text: 'Сегодня отдыхаю', background: '#D97757', foreground: '#512315' }

describe('Status', () => {
    it('shows the text with the given colors', () => {
        render(<Status {...base} />)
        expect(screen.getByText('Сегодня отдыхаю').parentElement).toHaveStyle({
            backgroundColor: '#D97757',
            color: '#512315',
        })
    })

    it('stays visible without expiry and before it', () => {
        const { rerender } = render(<Status {...base} expiresAt={null} />)
        expect(screen.getByText('Сегодня отдыхаю')).toBeInTheDocument()
        rerender(<Status {...base} expiresAt={new Date(Date.now() + 60_000).toISOString()} />)
        expect(screen.getByText('Сегодня отдыхаю')).toBeInTheDocument()
    })

    it('is hidden after expiry', () => {
        render(<Status {...base} expiresAt={new Date(Date.now() - 1000).toISOString()} />)
        expect(screen.queryByText('Сегодня отдыхаю')).toBeNull()
    })

    it('shows full text in a tooltip on hover when truncated', () => {
        render(<Status {...base} text="В отпуске до понедельника, отвечаю редко" />)
        const textEl = screen.getByText('В отпуске до понедельника, отвечаю редко')
        Object.defineProperty(textEl, 'scrollWidth', { value: 260, configurable: true })
        Object.defineProperty(textEl, 'clientWidth', { value: 120, configurable: true })

        fireEvent.mouseEnter(textEl.parentElement!)
        expect(screen.getByRole('tooltip')).toHaveTextContent(
            'В отпуске до понедельника, отвечаю редко',
        )

        fireEvent.mouseLeave(textEl.parentElement!)
        expect(screen.queryByRole('tooltip')).toBeNull()
    })
})
