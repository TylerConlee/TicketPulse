// TicketPulse brand theme for the Tailwind CDN build. Loaded right after
// https://cdn.tailwindcss.com on every page. Colors and usage: BRAND.md.
tailwind.config = {
  theme: {
    extend: {
      colors: {
        brand: {
          50: '#FDF4FF', 100: '#FAE8FF', 200: '#F5D0FE', 300: '#F0ABFC', 400: '#E879F9',
          500: '#C026D3', 600: '#A21CAF', 700: '#86198F', 800: '#701A75', 900: '#4A044E'
        },
        ink: '#1A1523'
      },
      fontFamily: {
        display: ['"Space Grotesk"', 'ui-sans-serif', 'system-ui', 'sans-serif']
      }
    }
  }
};
